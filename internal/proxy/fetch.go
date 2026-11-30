package proxy

import (
	"context"
	"errors"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// FetchForSync applies the same token renewal and retry rules on the sync lane.
func (h *Handler) FetchForSync(ctx context.Context, accountID string, request olist.Request) (*olist.Response, Report, error) {
	var report Report
	res, f := h.fetch(ctx, nil, accountID, request, ratelimit.LaneSync, &report)
	if f == nil {
		return res, report, nil
	}
	cause := f.cause
	if telemetry.CauseText(cause) == "" {
		cause = telemetry.WrapCause("Olist read failed", cause)
	}
	if f.code == errAccountInactive.code {
		cause = jobs.ErrPauseAccount
	}
	if f.code == errPermission.code {
		return &olist.Response{Status: f.status}, report, nil
	}
	return nil, report, &telemetry.Failure{Detail: f.message, Status: f.upstreamStatus, Cause: cause}
}

// fetch reads from Olist for one account until it has a response to forward or
// a final failure. Each attempt uses the budget of the account. A 401 gets one
// retry with a new token; that retry does not count against the retry policy.
func (h *Handler) fetch(ctx context.Context, cred *policy.Credential, accountID string, request olist.Request, lane ratelimit.Lane, report *Report) (*olist.Response, *failure) {
	if report.readLimitReached() {
		return nil, errReadLimit.because(nil)
	}
	budget := h.budgets.For(accountID)
	token, f := h.token(ctx, accountID)
	if f != nil {
		return nil, f
	}
	renewed := false
	var limitedResponse *olist.Response
	for failures := 0; ; {
		request.Token = token
		res, limited, err := h.attempt(ctx, cred, accountID, budget, request, lane, report)

		if res != nil && res.Status == http.StatusUnauthorized && !limited {
			if report.readLimitReached() {
				return nil, errReadLimit.because(nil)
			}
			if renewed {
				failure := errCredential.because(nil)
				failure.upstreamStatus = res.Status
				if err == nil && !res.EchoesToken(token) {
					failure.upstream = res
				}
				return nil, failure
			}
			renewed = true
			if token, f = h.renew(ctx, accountID, token); f != nil {
				f.upstreamStatus = res.Status
				if err == nil && !res.EchoesToken(request.Token) {
					f.upstream = res
				}
				return nil, f
			}
			continue
		}

		f, transient := h.classify(ctx, res, limited, err)
		if f == nil {
			if res.EchoesToken(token) {
				f := errBadResponse.because(telemetry.NewCause("Olist response echoes its authorization token"))
				f.upstreamStatus = res.Status
				return nil, f
			}
			return res, nil
		}
		if res != nil {
			f.upstreamStatus = res.Status
			if err == nil && res.Status >= http.StatusBadRequest && !res.EchoesToken(token) {
				f.upstream = res
			}
		}
		if limited {
			limitedResponse = f.upstream
		} else if f.code == errRateLimited.code && res == nil {
			f.upstream = limitedResponse
			if limitedResponse != nil {
				f.upstreamStatus = limitedResponse.Status
			}
		}
		failures++
		if !transient || failures >= h.retry.Attempts {
			return nil, f
		}
		if report.readLimitReached() {
			if f.code == errRateLimited.code {
				return nil, f
			}
			return nil, errReadLimit.because(f.cause)
		}
		if !retry.Pause(ctx, max(h.retry.Backoff(failures, h.jitter), f.retryAfter)) {
			if ctx.Err() != nil {
				stopped := contextFailure(ctx).because(f.cause)
				stopped.upstreamStatus = f.upstreamStatus
				return nil, stopped
			}
			return nil, f
		}
	}
}

// attempt sends one request within the per-credential rate and the account
// budget. It frees the concurrency slot before it returns, so that no slot
// stays in use during a backoff pause.
func (h *Handler) attempt(ctx context.Context, cred *policy.Credential, accountID string, budget *ratelimit.Budget, request olist.Request, lane ratelimit.Lane, report *Report) (res *olist.Response, limited bool, err error) {
	if cred != nil {
		if err := h.credLimits.Wait(ctx, cred.ID, accountID, cred.RatePerMinute); err != nil {
			return nil, false, err
		}
	}
	release, waited, err := budget.Acquire(ctx, lane)
	report.BudgetWait += waited
	if err != nil {
		return nil, false, err
	}
	defer release()
	report.Attempts++
	res, err = h.client.Get(ctx, request)
	if res != nil {
		if res.Status == http.StatusTooManyRequests {
			report.RateLimited++
		}
		limited = budget.Observe(lane, res.Status, res.Header)
	}
	return res, limited, err
}

// classify returns nil for a response that goes to the caller. For all other
// results it returns the failure, and whether a new attempt can help.
func (h *Handler) classify(ctx context.Context, res *olist.Response, limited bool, err error) (f *failure, retry bool) {
	final := func(f failure) (*failure, bool) { return f.because(err), false }
	transient := func(f failure) (*failure, bool) {
		if res != nil {
			f.retryAfter, _ = ratelimit.RetryAfter(res.Header, h.now())
		}
		return f.because(err), true
	}

	var wait *ratelimit.WaitError
	switch {
	case errors.As(err, &wait):
		if errors.Is(wait, context.Canceled) {
			return final(errCanceled)
		}
		f := errRateLimited
		f.retryAfter = wait.Delay
		return final(f)
	// The status decides before a failure of the body.
	case limited:
		return transient(errRateLimited)
	case res != nil && res.Status == http.StatusForbidden:
		return final(errPermission)
	case res != nil && res.Status >= http.StatusInternalServerError:
		return transient(errUnavailable)
	case err != nil && ctx.Err() != nil:
		return final(contextFailure(ctx))
	case errors.Is(err, olist.ErrTooLarge):
		return final(errTooLarge)
	case errors.Is(err, olist.ErrTimeout):
		return transient(errTimeout)
	case errors.Is(err, olist.ErrTransport):
		return transient(errUnavailable)
	case err != nil:
		return final(errInternal)
	// A redirect is not followed, and its target stays inside the gateway.
	case res.Status < http.StatusOK || res.Status >= http.StatusMultipleChoices && res.Status < http.StatusBadRequest:
		return errBadResponse.because(telemetry.NewCause("unexpected Olist informational or redirect response")), false
	}
	return nil, false
}

func (h *Handler) token(ctx context.Context, accountID string) (string, *failure) {
	token, err := h.tokens.Token(ctx, accountID)
	if err != nil {
		return "", tokenFailure(ctx, err)
	}
	return token, nil
}

// renew reports a token that Olist rejected and gets the next one.
func (h *Handler) renew(ctx context.Context, accountID, rejected string) (string, *failure) {
	if err := h.tokens.Rejected(ctx, accountID, rejected); err != nil {
		return "", tokenFailure(ctx, err)
	}
	return h.token(ctx, accountID)
}

func tokenFailure(ctx context.Context, err error) *failure {
	switch {
	case ctx.Err() != nil:
		return contextFailure(ctx).because(err)
	case errors.Is(err, ErrNotAuthorized):
		return errAccountInactive.because(err)
	case errors.Is(err, ErrTemporary):
		return errUnavailable.because(err)
	}
	return errTokenUnavailable.because(err)
}

func (r *Report) readLimitReached() bool {
	return r.readAttemptLimit > 0 && r.Attempts >= r.readAttemptLimit
}
