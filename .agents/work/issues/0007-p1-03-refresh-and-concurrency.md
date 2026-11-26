# 0007: P1-03 Token refresh and concurrency

- status: open
- agent: terra
- branch: issue/0007-refresh
- depends-on: 0006
- touches: internal/oauth, internal/storage
- docs: ARCH.md

## Goal
Refresh before expiry, once per account at a time, with the new pair stored before use. See `PLAN.md` section 6.2.

## Acceptance criteria
- [ ] One refresh per account under concurrent requests (test with many goroutines).
- [ ] Lock: in-process mutex, plus PostgreSQL advisory lock for several instances.
- [ ] Re-read the state after the lock is taken.
- [ ] Failure between Olist refresh and local commit sets `reauthorization_required`.
- [ ] A 401 causes at most one refresh and retry.
- [ ] A clock is injected for tests.

## Notes
Refresh token rotation is a conservative assumption until P0-04 confirms it. Read D0031 (rotation handling, daily refresh deadline, revocation), D0036 and D0037.

Inherited from 0006 (coordinator review):
- `oauth.Manager.Token` today returns `ErrReauthorizationRequired` when the access token is expired. That is wrong once refresh exists: an expired access token with a valid refresh token must refresh, not fail. Only a failed or impossible refresh sets `reauthorization_required`.
- `internal/oauth` calls `time.Now()` directly. Inject a clock (one small interface, shared with the refresh loop) and use it everywhere in the package, including state expiry.
- Background refresh loop (D0031): refresh every active account before its refresh token is 1 day old (`refresh_expires_at`, or `obtained_at` + 24 h when the provider gave no value), with a configurable margin, even when the account is idle. One failing account must not stop the loop for the others.
- Implement the `Rejected` side of the D0037 token interface with the signature `Rejected(ctx context.Context, accountID, rejectedToken string) error` (issue 0008 runs in parallel and the wiring in 0009 adapts to this signature): after a `401`, refresh at most once, guarded by the token version, so many concurrent `401` responses cause one refresh.

## Log
- Not started.

## Follow-ups
- none

## Result
