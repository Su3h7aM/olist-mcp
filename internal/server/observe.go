package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// requestIDHeader names the response header with the ID of a request. The
// gateway makes each ID. It never takes one from a caller.
const requestIDHeader = "X-Request-Id"

// durationBounds are the buckets of the request duration, in seconds. A proxy
// request can wait for its budget up to its timeout.
var durationBounds = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// route says how to observe the requests of one pattern.
type route struct {
	// name is the route label when the request reports none.
	name string
	// probe marks a route that machines call all the time. Only its failures
	// are in the normal log.
	probe bool
}

var proxyRoute = route{name: unmatchedRoute}

func probeRoute(path string) route { return route{name: path, probe: true} }

// Observer writes one log line and the metrics for each request.
type Observer struct {
	logger   *slog.Logger
	requests *telemetry.Counter
	duration *telemetry.Histogram
	attempts *telemetry.Counter
}

// NewObserver registers the request metrics and logs to logger.
func NewObserver(logger *slog.Logger, metrics *telemetry.Registry) *Observer {
	return &Observer{
		logger: logger,
		requests: metrics.NewCounter("gateway_requests_total",
			"HTTP requests that the gateway answered.", "route", "account", "credential", "status", "code"),
		duration: metrics.NewHistogram("gateway_request_duration_seconds",
			"Time to answer an HTTP request, with all waits and upstream attempts.", durationBounds, "route"),
		attempts: metrics.NewCounter("gateway_upstream_attempts_total",
			"Requests that the gateway sent to Olist.", "account"),
	}
}

type obsStateKey struct{}

type obsState struct {
	requestID   string
	report      proxy.Report
	clientIP    string
	credID      string
	credName    string
	tokenPrefix string
}

// Report records what a handler knows about the request of ctx. It is the
// report function of the proxy. It does nothing for a context that no observed
// request owns.
func Report(ctx context.Context, report proxy.Report) {
	if slot, ok := ctx.Value(obsStateKey{}).(*obsState); ok {
		slot.report = report
	}
}

// ReplicaReadFailed records a failed replica read without its error or request data.
func (o *Observer) ReplicaReadFailed(ctx context.Context) {
	if slot, ok := ctx.Value(obsStateKey{}).(*obsState); ok {
		o.logger.WarnContext(context.WithoutCancel(ctx), "replica read failed", "request_id", slot.requestID)
	}
}

func recordClientIP(ctx context.Context, ip string) {
	if slot, ok := ctx.Value(obsStateKey{}).(*obsState); ok {
		slot.clientIP = ip
	}
}

func recordCredential(ctx context.Context, cred *policy.Credential) {
	if slot, ok := ctx.Value(obsStateKey{}).(*obsState); ok && cred != nil {
		slot.credID = cred.ID
		slot.credName = cred.Name
		slot.tokenPrefix = cred.TokenPrefix
	}
}

func recordFailedAuth(ctx context.Context, tokenPrefix string) {
	if slot, ok := ctx.Value(obsStateKey{}).(*obsState); ok {
		slot.tokenPrefix = tokenPrefix
	}
}

// observe measures a request, recovers a panic of its handler, writes its
// structured log line, and enqueues an access_log entry when accessLog is set.
func (o *Observer) observe(rt route, accessLog *AccessLogger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := rand.Text()
		w.Header().Set(requestIDHeader, id)
		state := &obsState{requestID: id}
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			value := recover()
			// net/http uses this value to drop a connection in silence.
			if value == http.ErrAbortHandler {
				panic(value)
			}
			cut := value != nil && o.panicked(recorder, &state.report, id, value)
			elapsed := time.Since(start)
			status := recorder.sent()
			o.record(r.Context(), rt, id, status, elapsed, state)
			if accessLog != nil && !rt.probe {
				accessLog.Record(buildAccessLogEntry(start, id, r, status, recorder.bytes, elapsed, state))
			}
			if cut {
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), obsStateKey{}, state)))
	})
}

// panicked logs a panic without its value, which can hold any data, and
// answers the request if no answer started. It reports true when an answer had
// started: the connection must then be cut, so that the caller cannot take a
// part of a response for the whole.
func (o *Observer) panicked(w *statusRecorder, report *proxy.Report, id string, value any) (cut bool) {
	cause := "a value that is no error"
	if err, ok := value.(error); ok {
		cause = telemetry.Describe(err)
	}
	o.logger.Error("panic", "request_id", id, "cause", cause, "stack", string(debug.Stack()))
	if w.status != 0 {
		return true
	}
	failed := proxy.WriteInternalError(w)
	report.Status, report.Code = failed.Status, failed.Code
	return false
}

func (o *Observer) record(ctx context.Context, rt route, id string, status int, elapsed time.Duration, state *obsState) {
	report := state.report
	name := cmp.Or(report.Route, rt.name)
	account := report.Account
	if strings.Contains(account, ",") {
		account = ""
	}
	o.requests.Add(1, name, account, state.credName, strconv.Itoa(status), report.Code)
	o.duration.Observe(elapsed.Seconds(), name)
	if report.AccountAttempts != nil {
		for slug, attempts := range report.AccountAttempts {
			o.attempts.Add(float64(attempts), slug)
		}
	} else if report.Attempts > 0 {
		o.attempts.Add(float64(report.Attempts), account)
	}

	level := slog.LevelInfo
	switch {
	case status >= http.StatusInternalServerError || status == http.StatusUnauthorized:
		level = slog.LevelWarn
	case rt.probe && status < http.StatusBadRequest:
		level = slog.LevelDebug
	}
	attrs := []slog.Attr{
		slog.String("request_id", id),
		slog.String("route", name),
		slog.String("account", report.Account),
		slog.String("credential", state.credName),
		slog.Int("status", status),
		slog.Int("attempts", report.Attempts),
		slog.Float64("duration_ms", float64(elapsed.Microseconds())/1000),
		slog.String("code", report.Code),
	}
	if report.ReadEstimatedRows != 0 {
		attrs = append(attrs, slog.Int("read_estimated_rows", report.ReadEstimatedRows), slog.Int("read_returned_rows", report.ReadReturnedRows))
	}
	if report.Cause != nil {
		attrs = append(attrs, slog.String("cause", telemetry.Describe(report.Cause)))
		if telemetry.StageOf(report.Cause) != "" {
			attrs = append(attrs, slog.GroupAttrs("replica_failure", telemetry.FailureFields(report.Cause)...))
		}
	}
	// The line must be written also when the caller is gone.
	o.logger.LogAttrs(context.WithoutCancel(ctx), level, "request", attrs...)
}

func buildAccessLogEntry(occurredAt time.Time, id string, r *http.Request, status int, responseBytes int64, elapsed time.Duration, state *obsState) AccessLogEntry {
	var credID *string
	if state.credID != "" {
		v := state.credID
		credID = &v
	}
	accountSlug := cmp.Or(state.report.Account, state.report.RequestedAccount)
	path := r.URL.EscapedPath()
	var query string
	if path != mcpPath {
		query = sanitizeQueryString(r.URL.RawQuery)
	}
	return AccessLogEntry{
		OccurredAt:     occurredAt.UTC(),
		RequestID:      id,
		CredentialID:   credID,
		CredentialName: state.credName,
		TokenPrefix:    state.tokenPrefix,
		ClientIP:       state.clientIP,
		AccountSlug:    accountSlug,
		OperationID:    state.report.OperationID,
		Method:         r.Method,
		Path:           path,
		QueryString:    query,
		FixedFilters:   state.report.FixedFilters,
		Status:         status,
		ErrorCode:      state.report.Code,
		Attempts:       state.report.Attempts,
		ReadSource:     state.report.ReadSource,
		ReadThroughs:   state.report.ReadThroughs,
		DurationMs:     float64(elapsed.Microseconds()) / 1000,
		ResponseBytes:  responseBytes,
	}
}

// sanitizeQueryString keeps account selection in the account column and drops
// any access_token parameter (D0046).
func sanitizeQueryString(raw string) string {
	if raw == "" {
		return ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	changed := false
	for k := range values {
		if strings.EqualFold(k, "access_token") || strings.EqualFold(k, "contas") {
			delete(values, k)
			changed = true
		}
	}
	if !changed {
		return raw
	}
	return values.Encode()
}

// statusRecorder remembers the status and byte count of a response.
type statusRecorder struct {
	http.ResponseWriter
	status int // zero until the response starts
	bytes  int64
}

func (r *statusRecorder) WriteHeader(status int) {
	// An informational status does not start the final response.
	if r.status == 0 && status >= http.StatusOK {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap gives http.ResponseController the writer of the server.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// sent returns the status that the caller gets.
func (r *statusRecorder) sent() int { return cmp.Or(r.status, http.StatusOK) }
