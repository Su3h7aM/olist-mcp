package proxy

import "net/http"

// Report describes the end of one caller request, for logs and metrics. It
// holds no token, query string, header or body, except possibly inside Cause.
type Report struct {
	// Account is the slug of a registered, granted account. It is empty when
	// the request did not reach one, so it never holds free text of a caller.
	Account string
	// RequestedAccount is the validated account slug from the request path,
	// recorded for the access log even when the account is unknown or denied.
	RequestedAccount string
	// Route is the path template of the allowlist that the request matched,
	// such as "/pedidos/{idPedido}". It is empty when none matched.
	Route string
	// OperationID is the catalog operation ID of the matched route.
	OperationID string
	// FixedFilters holds the fixed filters applied to the upstream request.
	FixedFilters map[string][]string
	// Status is the HTTP status of the answer.
	Status int
	// Code is the error code of the answer. It is empty for a response that
	// came from Olist.
	Code string
	// Attempts is the number of requests sent to Olist.
	Attempts int
	// Cause is the error behind a failure, if there is one. Its text can hold
	// data of a request or of a response: never write that text to a log.
	Cause error
}

// WriteUnauthorized answers a caller that gave no valid service credential.
// The code that authenticates the caller is not part of the proxy, but its
// error has the form of all errors of the proxy (D0038).
func WriteUnauthorized(w http.ResponseWriter) Report {
	w.Header().Set("WWW-Authenticate", "Bearer")
	return errUnauthorized.answer(w)
}

// WriteInternalError answers a request that failed inside the gateway, outside
// of the proxy.
func WriteInternalError(w http.ResponseWriter) Report {
	return errInternal.answer(w)
}

// answer writes the failure and returns the part of the report that it fills.
func (f failure) answer(w http.ResponseWriter) Report {
	f.write(w)
	return Report{Status: f.status, Code: f.code, Cause: f.cause}
}
