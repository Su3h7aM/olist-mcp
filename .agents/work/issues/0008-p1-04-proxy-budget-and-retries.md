# 0008: P1-04 GET proxy, route allowlist, budget and retries

- status: in-progress
- agent: sonnet
- branch: issue/0008-proxy
- depends-on: 0014 (merged); 0007 only for the real token source (D0037)
- touches: internal/proxy, internal/olist, internal/config (additive), docs/olist-api.md (allowlist section)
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
Read D0032, D0035, D0037 and `docs/olist-api.md`.

Design guidance from the coordinator:

- D0037: `internal/proxy` declares the token interface it needs (for example `Token(ctx, accountID) (string, error)` and `Rejected(ctx, accountID, token)` after a `401`) and an account resolver (`slug -> account_id`, only registered and `active` accounts; an unknown slug and a non-active account give different errors). Test with fakes. Do not edit `cmd/gateway`; expose an `http.Handler` constructor.
- Allowlist: generate it from the canonical OpenAPI (89 GET operations, `docs/olist-api.md`). Store the approved list in the repository as data (path templates such as `/pedidos/{idPedido}`), match the request path against the templates segment by segment, and reject everything else. Start with all JSON GET operations except binary ones (document which you exclude and why). The canonical spec is at the URL in `docs/olist-api.md`; a local copy may be in `.agents/scratch/0004/tiny-swagger.json`. Check its SHA-256 against `docs/olist-api.md` before you use it. Keep the generator reproducible (a small Go program or test helper, not a hand-written list).
- `internal/olist`: the shared upstream client (base URL from trusted config, `Authorization: Bearer`, no redirects followed, response size limit, timeouts). The sync engine reuses it later, so keep proxy-specific logic out of it.
- Request handling: only `GET` (and reject `HEAD`/others with 405); reject encoded traversal (`%2e%2e`, `%2f`), absolute URLs, `//`, and any caller header that carries credentials (`Authorization`, `Cookie`, `Proxy-Authorization`, `X-Forwarded-*` host overrides). Forward only an allowlist of request headers (for example `Accept`). Pass the query string through after validation. Never return upstream `Set-Cookie` or any header that can carry a token.
- Retries: bounded attempts with exponential backoff and jitter (jitter source injectable), for `429`, `5xx` and transient transport errors on GET. `Retry-After` honored (reuse the parser in `internal/ratelimit`; export it there rather than copying, a small additive change to that package is allowed). One `401`: report the token as rejected, get a new token, retry once; a second `401` returns an error. `403` is a permission error, not retried. Each attempt goes through `Budget.Acquire`.
- Errors to the caller are typed JSON with a stable `code` (for example `account_not_found`, `account_not_authorized`, `route_not_allowed`, `rate_limited`, `upstream_unavailable`, `upstream_timeout`, `permission_denied`) and never echo tokens. A successful upstream response is passed through unchanged (status, body, `Content-Type`, the `X-RateLimit-*` headers).
- Config (additive in `internal/config`): budget values with conservative defaults (for example 30 requests per minute, burst 3, 2 concurrent, reserve 10, max block 2 minutes), upstream timeout, max response size, retry count.

Budget values are configuration. The plan's start values are conservative; the Olist limit per account is not known until P0-04 and the live test.

Budget from 0014 (merged): read the `## Result` of `.agents/work/issues/0014-p1-04a-per-account-budget.md` for the call order (`Acquire` per attempt with a deadline, `Observe` on every response, `release` before any backoff pause). Follow-ups from 0014 that belong here:
- `Observe` does not block on `503` with `Retry-After`. If the retry loop needs that value, export the existing parser from `internal/ratelimit` (one parser, no copy).
- `internal/ratelimit` has no defaults. The gateway configuration must supply `PerMinute`, `Burst`, `MaxConcurrent`, `Reserve` and `MaxBlock`, with conservative defaults in `internal/config`.

## Log
- Started. Read the docs. Spec copy `.agents/scratch/0004/tiny-swagger.json` matches the SHA-256 in `docs/olist-api.md`, so no download is necessary.

## Follow-ups
- none

## Result
