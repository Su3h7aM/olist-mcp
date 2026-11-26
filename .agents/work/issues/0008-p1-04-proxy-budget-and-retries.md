# 0008: P1-04 GET proxy, route allowlist, budget and retries

- status: open
- agent: -
- branch: issue/0008-proxy
- depends-on: 0007, 0014
- touches: internal/proxy, internal/olist
- docs: ARCH.md

## Goal
Forward allowlisted GET requests for one account with a per-account budget and bounded retries. See `PLAN.md` section 6.3.

## Acceptance criteria
- [ ] Route is `GET /v1/accounts/{slug}/{route}`. The slug is resolved only against registered accounts.
- [ ] Path traversal, absolute URLs, foreign hosts, credential headers from the caller, and non-GET methods are rejected.
- [ ] Redirects are not followed.
- [ ] Use the per-account budget from `internal/ratelimit` (issue 0014) for every upstream attempt.
- [ ] `Retry-After` honored. Exponential backoff with jitter for 429, 5xx and transient errors, bounded attempts. Each attempt uses budget.
- [ ] Response size and timeouts are limited.

## Notes
Budget values are configuration. The plan's start values are conservative; the Olist limit per account is not known until P0-04 and the live test.

Budget from 0014 (merged): read the `## Result` of `.agents/work/issues/0014-p1-04a-per-account-budget.md` for the call order (`Acquire` per attempt with a deadline, `Observe` on every response, `release` before any backoff pause). Follow-ups from 0014 that belong here:
- `Observe` does not block on `503` with `Retry-After`. If the retry loop needs that value, export the existing parser from `internal/ratelimit` (one parser, no copy).
- `internal/ratelimit` has no defaults. The gateway configuration must supply `PerMinute`, `Burst`, `MaxConcurrent`, `Reserve` and `MaxBlock`, with conservative defaults in `internal/config`.

## Log
- Not started.

## Follow-ups
- none

## Result
