# 0007: P1-03 Token refresh and concurrency

- status: done
- agent: terra-2
- branch: issue/0007-refresh
- depends-on: 0006
- touches: internal/oauth, internal/storage
- docs: ARCH.md

## Goal
Refresh before expiry, once per account at a time, with the new pair stored before use. See `PLAN.md` section 6.2.

## Acceptance criteria
- [x] One refresh per account under concurrent requests (test with many goroutines).
- [x] Lock: in-process mutex, plus PostgreSQL advisory lock for several instances.
- [x] Re-read the state after the lock is taken.
- [x] Failure between Olist refresh and local commit sets `reauthorization_required`.
- [x] A 401 causes at most one refresh and retry.
- [x] A clock is injected for tests.

## Notes
Refresh token rotation is a conservative assumption until P0-04 confirms it. Read D0031 (rotation handling, daily refresh deadline, revocation), D0036 and D0037.

Inherited from 0006 (coordinator review):
- `oauth.Manager.Token` today returns `ErrReauthorizationRequired` when the access token is expired. That is wrong once refresh exists: an expired access token with a valid refresh token must refresh, not fail. Only a failed or impossible refresh sets `reauthorization_required`.
- `internal/oauth` calls `time.Now()` directly. Inject a clock (one small interface, shared with the refresh loop) and use it everywhere in the package, including state expiry.
- Background refresh loop (D0031): refresh every active account before its refresh token is 1 day old (`refresh_expires_at`, or `obtained_at` + 24 h when the provider gave no value), with a configurable margin, even when the account is idle. One failing account must not stop the loop for the others.
- Implement the `Rejected` side of the D0037 token interface with the signature `Rejected(ctx context.Context, accountID, rejectedToken string) error` (issue 0008 runs in parallel and the wiring in 0009 adapts to this signature): after a `401`, refresh at most once, guarded by the token version, so many concurrent `401` responses cause one refresh.

## Log
- Read the OAuth flow, storage schema, and decisions D0031, D0035, D0036 and D0037.
- P0007-1 asks how to handle timeouts and HTTP 5xx responses when token rotation is uncertain. The retry and reauthorization requirements overlap. Refresh implementation awaits the decision.

- D0039 accepts bounded retries for uncertain results. Implementation resumed.
- The OAuth, storage and gateway race tests pass without `GATEWAY_TEST_DSN`; database tests were skipped. No refresh code has been added yet.
- A failed database commit can coincide with a database outage. In that case, a second write cannot immediately record `reauthorization_required`. The recovery behavior for this case is not confirmed; it must not allow reuse of a token that the provider may have rotated.

- 2026-11-26 (terra-2): took the issue over from terra before any code existed.
- Coordinator answer to the commit failure concern: if the provider accepts a refresh and the local commit fails while PostgreSQL is down, the gateway writes nothing and returns the error. No special recovery is necessary: the next attempt uses the stored old refresh token, which still works (no rotation) or gets `invalid_grant`, then `reauthorization_required` (D0039). Both are safe. If PostgreSQL is reachable, the gateway sets `reauthorization_required`; if that write fails too, it returns the error.
- Changes outside `touches:`: `internal/retry` (new) holds the backoff and the pause that were in `internal/proxy`, so that they are not duplicated; `proxy.RetryPolicy` is now an alias. `internal/config` has the refresh settings. `cmd/gateway` passes them and starts and stops the loop.
- "In-process mutex" is a shared flight for each `(account, version)`: callers share one request and its result, also a failure. "Advisory lock" is a transaction advisory lock for each account. `SaveTokens` (callback) takes it too, so a refresh cannot overwrite a newer consent.
- The provider request and the database writes do not follow caller cancellation, so a rotated token is not lost. Cancellation ends the wait of the caller, the wait for the lock and the retry pauses.
- Fixed in the shared response parser: the callback refused a large `refresh_expires_in` (the JSON number printed with an exponent).
- Checks: `go test -race` repeated with PostgreSQL 18. Tests fail when the version check, the advisory lock, the reauthorization after a failed commit, the detached request, the detached write or the rejected-token comparison is removed. A manual run of `gateway serve` against a fake provider got SIGTERM during a refresh request: exit status 0 and the new pair was stored.

## Follow-ups
- 0009: map `oauth.ErrNotAuthorized` and `oauth.ErrReauthorizationRequired` to `proxy.ErrNotAuthorized`. D0039 wants `upstream_unavailable` for `oauth.ErrRefreshUnavailable`, but `proxy.tokenFailure` now gives `token_unavailable` for all other errors, so the proxy needs a change.
- 0009: keep the start of `RunRefreshLoop`, wait for it, and close the database pool after it, when `serve` moves to `internal/server`.
- Operations: a refresh holds one database connection while the provider answers. The default pool size of pgx is the larger of 4 and the CPU count. Set `pool_max_conns` in the database URL above the number of accounts.
- Operations: shutdown waits for a refresh request that is at the provider (client timeout 15 s, then the write, limit 10 s). The stop grace period of the container must allow this.
- Decide whether `Token` may return an access token that is inside the margin but not expired when the refresh fails temporarily. Today it returns `ErrRefreshUnavailable`.
- The callback waits for the account lock while a refresh runs. With three slow attempts this can pass the 30 s write timeout of the server.
- Token revocation (D0031) is not part of this issue.

## Result

### API

- `(*oauth.Manager).Token(ctx, accountID)`: returns the stored access token while it expires later than the access margin. Otherwise it refreshes first. A new token that is shorter than the margin is returned.
- `(*oauth.Manager).Rejected(ctx, accountID, rejectedToken)`: refreshes only while `rejectedToken` is the stored access token. Otherwise it returns nil.
- `(*oauth.Manager).RunRefreshLoop(ctx)`: blocks until `ctx` ends.
- Errors: `ErrNotAuthorized`, `ErrReauthorizationRequired`, and the new `ErrRefreshUnavailable` (temporary; tokens and status stay).
- `oauth.Config` has `Refresh`, and optional `Clock`, `Jitter` and `Logger`.
- Storage: `TokenState`, `UpdateTokens`, `RequireReauthorization` and `RefreshCandidates` replace `AccessToken`. `ConsumeState` takes the current time. No migration.

### Refresh behavior (D0039)

- Transport errors, timeouts, unusable responses and `5xx`: up to the configured attempts with backoff and jitter, then `ErrRefreshUnavailable`. Other statuses, for example `429`: one attempt, then the same error.
- `invalid_grant`, `invalid_client`, `unauthorized_client`, or a refresh token past `refresh_expires_at` (no request): `reauthorization_required`.
- The new pair is stored in the locked transaction before a caller gets it. A missing refresh token keeps the old one. A missing or zero `refresh_expires_in` stores no refresh expiry.
- If the result cannot be stored, the gateway sets `reauthorization_required` if the version did not change. If the commit did happen, the new pair stays and the account stays active.
- Logs have the account ID, the slug and a fixed reason. They hold no token, secret or provider text.

### Configuration

| variable | default | meaning |
| --- | --- | --- |
| `GATEWAY_REFRESH_ACCESS_MARGIN` | `5m` | refresh an access token this long before it expires |
| `GATEWAY_REFRESH_DEADLINE_MARGIN` | `2h` | the loop refreshes this long before the refresh deadline |
| `GATEWAY_REFRESH_INTERVAL` | `5m` | time between loop passes |
| `GATEWAY_REFRESH_ATTEMPTS` | `3` | attempts of one refresh with an uncertain result |
| `GATEWAY_REFRESH_BASE_DELAY` | `500ms` | first backoff |
| `GATEWAY_REFRESH_MAX_DELAY` | `5s` | largest backoff |

### Loop

`gateway serve` runs one pass at start and one after each interval. A pass takes the active accounts whose deadline (`refresh_expires_at`, or `obtained_at` + 24 h) is inside the deadline margin, oldest pair first, one at a time. It waits at most 1 minute for one account. A failure is logged, the other accounts continue, and the next pass tries again.

### The live test must confirm

- Whether a refresh returns a new refresh token (rotation), and whether the old one then gets `invalid_grant`.
- The status and body of token endpoint errors.
- Whether each refresh response has `expires_in` and `refresh_expires_in`, and whether `refresh_expires_in` decreases because of a maximum session lifetime. If it does, an account needs a new consent at that limit.
- The assumption that `refresh_expires_in` = 0 means no expiry (Keycloak behavior; not confirmed for Olist).
- The first live authorization already confirmed an access token of about 4 h and `refresh_expires_in` of 1 day on the code exchange (`docs/olist-api.md`).

### Known gaps

- The database tests of the refresh need `GATEWAY_TEST_DSN`; without it they are skipped.
- A response with success status but without a usable token pair counts as uncertain. A rotated token in it is lost, and the next attempt then requires a new consent.
