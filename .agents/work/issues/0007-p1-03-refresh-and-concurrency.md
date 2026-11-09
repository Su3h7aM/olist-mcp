# 0007: P1-03 Token refresh and concurrency

- status: open
- agent: -
- branch: issue/0007-refresh
- depends-on: 0006
- touches: internal/oauth, internal/storage
- docs: ARCH.md
- decision-ids: D0061-D0070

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
Refresh token rotation is a conservative assumption until P0-04 confirms it.

## Log
- Not started.

## Follow-ups
- none

## Result
