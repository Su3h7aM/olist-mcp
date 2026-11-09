# 0008: P1-04 GET proxy, route allowlist, budget and retries

- status: open
- agent: -
- branch: issue/0008-proxy
- depends-on: 0007
- touches: internal/proxy, internal/ratelimit, internal/olist
- docs: ARCH.md
- decision-ids: D0071-D0080

## Goal
Forward allowlisted GET requests for one account with a per-account budget and bounded retries. See `PLAN.md` section 6.3.

## Acceptance criteria
- [ ] Route is `GET /v1/accounts/{slug}/{route}`. The slug is resolved only against registered accounts.
- [ ] Path traversal, absolute URLs, foreign hosts, credential headers from the caller, and non-GET methods are rejected.
- [ ] Redirects are not followed.
- [ ] Token bucket per account, below the Olist limit, with burst and concurrency caps.
- [ ] `Retry-After` honored. Exponential backoff with jitter for 429, 5xx and transient errors, bounded attempts. Each attempt uses budget.
- [ ] Response size and timeouts are limited.

## Notes
Budget values are configuration. The plan's start values are conservative; the Olist limit per account is not known until P0-04 and the live test.

## Log
- Not started.

## Follow-ups
- none

## Result
