package oauth

import (
	"context"
	"errors"
	"net"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// authorizationStage names the step of an authorization that failed.
type authorizationStage string

const (
	stageState         authorizationStage = "state"
	stageProviderError authorizationStage = "provider_error"
	stageCode          authorizationStage = "code"
	stageCredentials   authorizationStage = "credentials"
	stageExchange      authorizationStage = "exchange"
	stageTokenResponse authorizationStage = "token_response"
	stageSaveTokens    authorizationStage = "save_tokens"
)

// authorizationFailure describes a failed authorization for the log. Its
// fields are safe to log: they hold no text that the browser, the provider or
// the database chose.
type authorizationFailure struct {
	stage authorizationStage
	// reason is an OAuth error code or a short category.
	reason string
	// httpStatus is the status of the token endpoint, or zero without one.
	httpStatus int
}

func (m *Manager) logAuthorizationFailure(accountID string, failure authorizationFailure) {
	attrs := []any{"stage", string(failure.stage), "reason", failure.reason}
	if accountID != "" {
		attrs = append(attrs, "account_id", accountID)
	}
	if failure.httpStatus != 0 {
		attrs = append(attrs, "http_status", failure.httpStatus)
	}
	m.config.Logger.Warn("account authorization failed", attrs...)
}

// errorCodeReason returns code when it is a registered OAuth error code. Other
// text can hold anything, so it is not repeated.
func errorCodeReason(code string) string {
	switch code {
	case "access_denied", "invalid_client", "invalid_grant", "invalid_request", "invalid_scope",
		"server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_grant_type",
		"unsupported_response_type":
		return code
	}
	return "unrecognized_error_code"
}

// exchangeFailure describes a failed exchange of an authorization code. The
// error text can quote the response, so it is not used.
func exchangeFailure(err error) authorizationFailure {
	failure := authorizationFailure{stage: stageExchange}
	var response *oauth2.RetrieveError
	var network net.Error
	switch {
	case errors.As(err, &response):
		failure.httpStatus = response.Response.StatusCode
		failure.reason = "no_error_code"
		if response.ErrorCode != "" {
			failure.reason = errorCodeReason(response.ErrorCode)
		}
	case errors.Is(err, context.Canceled):
		failure.reason = "canceled"
	case errors.As(err, &network) && network.Timeout():
		failure.reason = "timeout"
	case errors.As(err, &network):
		failure.reason = "transport_error"
	default:
		failure.reason = "unusable_response"
	}
	return failure
}

// storeReason names a failed store call without its text, which can quote
// stored data.
func storeReason(err error) string {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return "not_found"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "storage_error"
}
