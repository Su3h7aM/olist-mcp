package proxy

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// FetchForSync applies the same token renewal and retry rules on the sync lane.
// An error matches jobs.ErrDeferred when the budget of the account, or a limit
// response, asks for a wait longer than syncWait allows. Give ctx the lease
// state of WithSyncLease.
func (h *Handler) FetchForSync(ctx context.Context, accountID string, request olist.Request) (*olist.Response, Report, error) {
	var report Report
	res, f := h.fetch(ctx, nil, accountID, request, ratelimit.LaneSync, &report)
	if f == nil {
		markSyncRead(ctx)
		return res, report, nil
	}
	cause := f.cause
	if telemetry.CauseText(cause) == "" {
		cause = telemetry.WrapCause("Olist read failed", cause)
	}
	var wait *ratelimit.WaitError
	if ctx.Err() == nil && errors.As(f.cause, &wait) {
		cause = &jobs.Deferral{Block: h.budgets.For(accountID).LimitBlock(ratelimit.LaneSync), Wait: wait.Delay}
	}
	if f.code == errAccountInactive.code {
		cause = jobs.ErrPauseAccount
	}
	if f.code == errPermission.code {
		markSyncRead(ctx)
		return &olist.Response{Status: f.status}, report, nil
	}
	return nil, report, &telemetry.Failure{Detail: f.message, Status: f.upstreamStatus, Cause: cause}
}

// fetch reads from Olist for one account until it has a response to forward or
// a final failure. Each attempt uses the budget of the account. A 401 gets one
// retry with a new token; that retry does not count against the retry policy.
func (h *Handler) fetch(ctx context.Context, cred *policy.Credential, accountID string, request olist.Request, lane ratelimit.Lane, report *Report) (*olist.Response, *failure) {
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
		if !transient {
			return nil, f
		}
		retryAfter := f.retryAfter
		if lane == ratelimit.LaneSync && limited {
			// The budget has the block of this response: not longer than its
			// longest block, and known also when the response gives no time.
			retryAfter = budget.LimitBlock(lane)
		}
		pause := max(h.retry.Backoff(failures, h.jitter), retryAfter)
		// The sync lane does not hold a worker for a long pause, also after the
		// last attempt: a limit response defers the job, and other failures go
		// to the backoff of the job or row.
		if lane == ratelimit.LaneSync {
			if limited && pause > syncWait(ctx) {
				return nil, f.because(&ratelimit.WaitError{Err: context.DeadlineExceeded, Delay: pause})
			}
			if !limited && pause > syncWaitLimit {
				return nil, f
			}
		}
		if failures >= h.retry.Attempts {
			return nil, f
		}
		if !retry.Pause(ctx, pause) {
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
	release, waited, err := acquire(ctx, budget, lane)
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

// acquire waits for the budget of the account. On the sync lane, a wait that
// would pass syncWait ends at once: a known wait when the queue starts or when a
// block starts during the wait. Its delay is the longest of the block and the
// pacing. The bound applies to the wait only, not to the request.
func acquire(ctx context.Context, budget *ratelimit.Budget, lane ratelimit.Lane) (func(), time.Duration, error) {
	if lane == ratelimit.LaneSync {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, syncWait(ctx))
		defer cancel()
	}
	return budget.Acquire(ctx, lane)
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
	case errors.Is(err, accounts.ErrNotAuthorized):
		return errAccountInactive.because(err)
	case errors.Is(err, accounts.ErrTemporary):
		return errUnavailable.because(err)
	}
	return errTokenUnavailable.because(err)
}
