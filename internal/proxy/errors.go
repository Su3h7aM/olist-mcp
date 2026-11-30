package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

// failure is an error that the caller of the proxy receives. Its text is fixed,
// so it can never carry a token, upstream content or an internal error.
type failure struct {
	status  int
	code    string
	message string
	// retryAfter is the wait that the caller must respect. Zero means that no
	// wait is known.
	retryAfter time.Duration
	// cause is the internal error behind the failure. It goes to the Report
	// only, never to the caller.
	cause          error
	upstream       *olist.Response
	upstreamStatus int
}

func (f *failure) Error() string { return f.message }

// The codes are a contract with the callers of the proxy. Do not change them.
var (
	errUnauthorized        = failure{status: http.StatusUnauthorized, code: "unauthorized", message: "a valid service credential is required"}
	errMethodNotAllowed    = failure{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "the route does not support this method"}
	errAbsoluteURL         = failure{status: http.StatusBadRequest, code: "invalid_request", message: "absolute URLs are not allowed"}
	errCallerHeader        = failure{status: http.StatusBadRequest, code: "invalid_request", message: "credential headers are not allowed"}
	errWriteKey            = failure{status: http.StatusBadRequest, code: "invalid_request", message: "a valid Idempotency-Key header is required"}
	errWriteConflict       = failure{status: http.StatusConflict, code: "idempotency_conflict", message: "this Idempotency-Key identifies a different write"}
	errWriteUncertain      = failure{status: http.StatusConflict, code: "write_uncertain", message: "the Olist write outcome is uncertain. Check Olist before starting a new write"}
	errWriteBody           = failure{status: http.StatusBadRequest, code: "invalid_request", message: "the request body must be valid JSON"}
	errUnexpectedWriteBody = failure{status: http.StatusBadRequest, code: "invalid_request", message: "this operation requires an empty request body"}
	errWriteBodySize       = failure{status: http.StatusRequestEntityTooLarge, code: "request_too_large", message: "the write body exceeds the size limit"}
	errWriteMedia          = failure{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", message: "use the operation’s supported content type without content encoding"}
	errQuery               = failure{status: http.StatusBadRequest, code: "invalid_request", message: "the query string is not valid"}
	errRouteNotAllowed     = failure{status: http.StatusNotFound, code: "route_not_allowed", message: "the route is not allowed"}
	errNoAccount           = failure{status: http.StatusNotFound, code: "account_not_found", message: "the account does not exist"}
	errAccountCount        = failure{status: http.StatusBadRequest, code: "invalid_request", message: "exactly one account is required"}
	errOperationDenied     = failure{status: http.StatusForbidden, code: "operation_not_allowed", message: "the credential is not allowed to call this operation"}
	errFilterOverride      = failure{status: http.StatusForbidden, code: "filter_not_allowed", message: "a fixed filter parameter cannot be sent by the caller"}
	errAccountInactive     = failure{status: http.StatusConflict, code: "account_not_authorized", message: "the account is not authorized"}
	errAccountLookup       = failure{status: http.StatusInternalServerError, code: "internal_error", message: "the account lookup failed"}
	errTokenUnavailable    = failure{status: http.StatusServiceUnavailable, code: "token_unavailable", message: "no access token is available"}
	errCredential          = failure{status: http.StatusBadGateway, code: "credential_rejected", message: "Olist rejected the credential of the account"}
	errPermission          = failure{status: http.StatusForbidden, code: "permission_denied", message: "Olist denied permission for this route"}
	errRateLimited         = failure{status: http.StatusTooManyRequests, code: "rate_limited", message: "the request limit of the account is reached"}
	errUnavailable         = failure{status: http.StatusBadGateway, code: "upstream_unavailable", message: "Olist is not available"}
	errBadResponse         = failure{status: http.StatusBadGateway, code: "upstream_invalid_response", message: "the response of Olist cannot be forwarded"}
	errTooLarge            = failure{status: http.StatusBadGateway, code: "response_too_large", message: "the response of Olist is too large"}
	errTimeout             = failure{status: http.StatusGatewayTimeout, code: "upstream_timeout", message: "the request timed out"}
	errCanceled            = failure{status: http.StatusServiceUnavailable, code: "request_canceled", message: "the request was canceled"}
	errInternal            = failure{status: http.StatusInternalServerError, code: "internal_error", message: "the request could not be completed"}
)

// contextFailure describes why the context of a request ended.
func contextFailure(ctx context.Context) failure {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errTimeout
	}
	return errCanceled
}

// because returns a copy of the failure with its internal cause.
func (f failure) because(err error) *failure {
	f.cause = err
	return &f
}

func (f failure) write(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("X-Content-Type-Options", "nosniff")
	if f.retryAfter > 0 {
		// Round up: an early retry finds the limit still active.
		seconds := int64(math.Ceil(f.retryAfter.Seconds()))
		header.Set("Retry-After", strconv.FormatInt(seconds, 10))
	}
	w.WriteHeader(f.status)
	body := map[string]map[string]string{"error": {"code": f.code, "message": f.message}}
	// A write error means that the caller is gone. There is no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}

var errReadLimit = failure{status: http.StatusTooManyRequests, code: "query_limit", message: "Use fewer relations."}
