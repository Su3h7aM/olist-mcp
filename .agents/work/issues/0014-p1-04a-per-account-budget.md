# 0014: P1-04a Per-account request budget

- status: done
- agent: sonnet
- branch: issue/0014-budget
- depends-on: 0001
- touches: internal/ratelimit, go.mod, go.sum
- docs: -

## Goal
A per-account request budget for Olist calls, as a standalone package that the proxy (0008) and the future sync engine use. See `PLAN.md` section 6.3, ARCH.md goal G3, D0032, and the facts in `docs/olist-api.md` (section "Request limits").

## Acceptance criteria
- [x] One budget per account key (the `account_id`, an opaque string to this package). Budgets of different accounts never affect each other.
- [x] Token bucket (`golang.org/x/time/rate`, D0035) with a configured conservative rate per minute and a small burst.
- [x] Concurrency cap per account (acquire/release, context aware).
- [x] Adapts to the Olist headers `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset` (seconds until reset): when `Remaining` falls to the configured reserve for other applications, callers wait until the reset time. Never raise the rate above the configured ceiling because of a header.
- [x] A limit response (`429`, or any error response with `X-RateLimit-Remaining: 0`) blocks the account until the reset time (or `Retry-After` when present). Expose this as a method; the retry loop itself belongs to 0008.
- [x] Waiting honors context cancellation and deadlines, and returns a typed error that says why (cancelled, or the wait would pass the deadline).
- [x] Clock is injectable; tests do not sleep in real time. Race-free under `go test -race` with many goroutines on one and on several accounts.
- [x] Counters needed by metrics later (waits, wait time, limit hits) are readable from the package without importing a metrics library.

## Notes
- Header parsing: tolerate missing or malformed headers (ignore them, keep the configured budget). Do not trust a negative or huge reset value: clamp it to a configured maximum.
- Keep the API small: for example `Registry.For(accountID) *Budget`, `Budget.Acquire(ctx) (release func(), error)`, `Budget.Observe(status int, h http.Header)`. You may choose other names. No knowledge of OAuth, HTTP routing or storage.
- Add only `golang.org/x/time/rate`. You may touch `go.mod`/`go.sum` only for this module; issue 0005 adds `pgx` in parallel, so expect a trivial conflict in those two files at rebase and keep both sides (`go mod tidy` after).

## Log
- Added `golang.org/x/time` v0.16.0 (D0035) and the package `internal/ratelimit`.
- Choices inside the scope of the issue (no proposal):
    - `X-RateLimit-Limit` sets the account rate to `Limit - Reserve`, at least 1 and at most `PerMinute`.
    - A limit response with no usable `Retry-After` or reset time blocks for 1 minute (the provider window), at most `MaxBlock`.
    - For a limit response, `Retry-After` has priority over the reset time and the reserve rule.
    - A negative or malformed header is ignored. A huge value is clamped to `MaxBlock`.
- Tests use an injected fake clock in `testing/synctest` bubbles. The stress test uses the system clock, which is virtual in a bubble.
- The advisor tool failed (`too_many_requests`) three times, so no second model reviewed the design or the diff.

## Follow-ups
- 0008: a `503` with `Retry-After` is not a limit response, so `Observe` does not block for it. If the retry loop needs that value, export the parser of `internal/ratelimit`; do not write a second one.
- Configuration: the program needs values for `PerMinute`, `Burst`, `MaxConcurrent`, `Reserve` and `MaxBlock`. The package has no defaults.
- v0.2: budgets are in process memory. A sync worker in a separate process does not share them.
- Live test (0004): confirm the over-limit status code and the header values.

## Result
Package `internal/ratelimit`: one budget for each account, with a token bucket, a concurrency cap, header adaptation and counters.

Public API:

- `Config{PerMinute, Burst, MaxConcurrent, Reserve, MaxBlock, Clock}`: one configuration for all accounts. A nil `Clock` selects the system clock.
- `NewRegistry(Config) (*Registry, error)` and `(*Registry).For(accountID string) *Budget`.
- `(*Budget).Acquire(ctx) (release func(), err error)`: the error is a `*WaitError`. `errors.Is` matches `context.Canceled` or `context.DeadlineExceeded`. `WaitError.Delay` is not zero when the necessary wait would pass the deadline.
- `(*Budget).Observe(status int, h http.Header) (limited bool)`.
- `(*Budget).Stats() Stats`: `Waits`, `WaitTime`, `LimitHits`.

Use in 0008:

1. Make one `Registry` for the process. Call `For` only after the slug resolves to a registered account.
2. For each upstream attempt, call `Acquire` with the request context. Set a deadline on that context.
3. After each response, call `Observe`, also on success. Then read the body and call `release`. On a transport error, only call `release`.
4. Call `release` before a backoff pause. If `limited` is true, a retry needs no extra limit pause: the next `Acquire` waits for the block. The retry loop still limits the number of attempts.

Known gaps:

- Requests already in flight can use part of the reserve: at most `MaxConcurrent - 1` requests after `Remaining` reaches the reserve.
- Waiting callers have no guaranteed order.
- A caller that is already in the queue for a slot does not fail early when a new block passes its deadline. It fails when it gets a slot or at the deadline.
- A registry keeps each budget for its full life.
