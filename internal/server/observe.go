package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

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
			"HTTP requests that the gateway answered.", "route", "account", "status", "code"),
		duration: metrics.NewHistogram("gateway_request_duration_seconds",
			"Time to answer an HTTP request, with all waits and upstream attempts.", durationBounds, "route"),
		attempts: metrics.NewCounter("gateway_upstream_attempts_total",
			"Requests that the gateway sent to Olist.", "account"),
	}
}

type reportKey struct{}

// Report records what a handler knows about the request of ctx. It is the
// report function of the proxy. It does nothing for a context that no observed
// request owns.
func Report(ctx context.Context, report proxy.Report) {
	if slot, ok := ctx.Value(reportKey{}).(*proxy.Report); ok {
		*slot = report
	}
}

// observe measures a request, recovers a panic of its handler and writes its
// log line.
func (o *Observer) observe(rt route, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := rand.Text()
		w.Header().Set(requestIDHeader, id)
		report := new(proxy.Report)
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			value := recover()
			// net/http uses this value to drop a connection in silence.
			if value == http.ErrAbortHandler {
				panic(value)
			}
			cut := value != nil && o.panicked(recorder, report, id, value)
			o.record(r.Context(), rt, id, recorder.sent(), time.Since(start), *report)
			if cut {
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), reportKey{}, report)))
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

func (o *Observer) record(ctx context.Context, rt route, id string, status int, elapsed time.Duration, report proxy.Report) {
	name := cmp.Or(report.Route, rt.name)
	o.requests.Add(1, name, report.Account, strconv.Itoa(status), report.Code)
	o.duration.Observe(elapsed.Seconds(), name)
	if report.Attempts > 0 {
		o.attempts.Add(float64(report.Attempts), report.Account)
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
		slog.Int("status", status),
		slog.Int("attempts", report.Attempts),
		slog.Float64("duration_ms", float64(elapsed.Microseconds())/1000),
		slog.String("code", report.Code),
	}
	if report.Cause != nil {
		attrs = append(attrs, slog.String("cause", telemetry.Describe(report.Cause)))
	}
	// The line must be written also when the caller is gone.
	o.logger.LogAttrs(context.WithoutCancel(ctx), level, "request", attrs...)
}

// statusRecorder remembers the status of a response.
type statusRecorder struct {
	http.ResponseWriter
	status int // zero until the response starts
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
	return r.ResponseWriter.Write(b)
}

// Unwrap gives http.ResponseController the writer of the server.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// sent returns the status that the caller gets.
func (r *statusRecorder) sent() int { return cmp.Or(r.status, http.StatusOK) }
