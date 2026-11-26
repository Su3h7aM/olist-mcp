# 0015: Handle the short Olist limit in the budget

- status: done
- agent: sol
- branch: issue/0015-short-limit
- depends-on: 0014, 0009
- touches: internal/ratelimit, internal/config (budget validation), docs/olist-api.md
- docs: docs/olist-api.md

## Goal
Apply D0040. The live test found a second Olist limit (`429`, `X-RateLimit-Limit: 4`, `X-RateLimit-Reset: 1`). Today `Budget.Observe` reads `X-RateLimit-Limit` on every response as the per-minute limit, so one short-limit `429` drops the account to 1 request per minute.

## Acceptance criteria
- [x] `Observe` changes the rate from `X-RateLimit-Limit` only for `2xx` responses. A `429` blocks until its reset and leaves the rate unchanged.
- [x] Config validation refuses `GATEWAY_BUDGET_BURST` or `GATEWAY_BUDGET_MAX_CONCURRENT` above 4, with a clear message that names the Olist short limit.
- [x] Tests: a short-limit `429` (`Limit: 4`, `Remaining: 0`, `Reset: 1`) blocks for 1 s and keeps the rate; a later `200` with `Limit: 60` still sets the rate; the existing tests still pass.

## Notes
Facts and numbers: `docs/olist-api.md`, section "Request limits". Small change; keep it in one change with its tests.

## Log

- Added tests for the short-limit `429`, an error with zero remaining requests, and a subsequent `200`. The rate limit race tests passed.
- Applied the same maximum to both environment settings. The config race tests passed with tests that accept 4 and refuse 5.
- `scripts/gate` passed lint, race tests and build. PostgreSQL tests were outside this run.

## Follow-ups

## Result

The Gateway updates the per-minute rate only after a successful Olist response. A limit response blocks the account for the time in `Retry-After` or until the reset, with no change to the rate. Set `GATEWAY_BUDGET_BURST` and `GATEWAY_BUDGET_MAX_CONCURRENT` to at most 4.
