package proxy

import (
	"net/http"
	"time"
)

// Report describes the end of one caller request, for logs and metrics. It
// holds no token, query string, header or body, except possibly inside Cause.
type Report struct {
	// Account contains the resolved account slugs, separated by commas.
	Account string
	// RequestedAccount contains the valid account slugs from the contas parameter,
	// recorded for the access log even when the account is unknown or denied.
	RequestedAccount string
	// Route is the path template of the allowlist that the request matched,
	// such as "/pedidos/{idPedido}". It is empty when none matched.
	Route string
	// OperationID is the catalog operation ID of the matched route.
	OperationID string
	// FixedFilters holds the fixed filters, qualified by slug for a merged read.
	FixedFilters map[string][]string
	// Status is the HTTP status of the answer.
	Status int
	// Code is the error code of the answer. It is empty for a response that
	// came from Olist.
	Code string
	// Attempts is the number of requests sent to Olist.
	Attempts int
	// RateLimited counts HTTP 429 responses. BudgetWait measures time in the account budget queue.
	RateLimited       int
	BudgetWait        time.Duration
	readAttemptLimit  int
	AccountAttempts   map[string]int
	ReadSource        string
	ReadThroughs      int
	ReadEstimatedRows int
	ReadReturnedRows  int
	// Cause is the error behind a failure, if there is one. Its text can hold
	// data of a request or of a response: never write that text to a log.
	Cause error
}

const (
	SourceReplica     = "replica"
	SourceReadThrough = "read_through"
	SourceLive        = "live"
	SourceMixed       = "mixed"
)

func (r *Report) RecordRead(source string) {
	if r.ReadSource == "" {
		r.ReadSource = source
	} else if r.ReadSource != source {
		r.ReadSource = SourceMixed
	}
	if source == SourceReadThrough {
		r.ReadThroughs++
	}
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

func WriteRouteNotAllowed(w http.ResponseWriter) {
	errRouteNotAllowed.write(w)
}

// answer writes the failure and returns the part of the report that it fills.
func (f failure) answer(w http.ResponseWriter) Report {
	f.write(w)
	return Report{Status: f.status, Code: f.code, Cause: f.cause}
}
