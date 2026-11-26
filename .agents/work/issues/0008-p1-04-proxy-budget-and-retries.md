# 0008: P1-04 GET proxy, route allowlist, budget and retries

- status: done
- agent: sonnet
- branch: issue/0008-proxy
- depends-on: 0014 (merged); 0007 only for the real token source (D0037)
- touches: internal/proxy, internal/olist, internal/config (additive), docs/olist-api.md (allowlist section)
- docs: ARCH.md

## Goal
Forward allowlisted GET requests for one account with a per-account budget and bounded retries. See `PLAN.md` section 6.3.

## Acceptance criteria
- [x] Route is `GET /v1/accounts/{slug}/{route}`. The slug is resolved only against registered accounts.
- [x] Path traversal, absolute URLs, foreign hosts, credential headers from the caller, and non-GET methods are rejected.
- [x] Redirects are not followed.
- [x] Use the per-account budget from `internal/ratelimit` (issue 0014) for every upstream attempt.
- [x] `Retry-After` honored. Exponential backoff with jitter for 429, 5xx and transient errors, bounded attempts. Each attempt uses budget.
- [x] Response size and timeouts are limited.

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
- Started. Read the docs. Spec copy `.agents/scratch/0004/tiny-swagger.json` matches the SHA-256 in `docs/olist-api.md`, so no download was necessary.
- Exported `ratelimit.RetryAfter` and `ratelimit.LimitHeaders`. The block rules of `Observe` did not change.
- Added `internal/olist` (one GET), `internal/proxy` (checks, attempt loop, typed errors), `routegen` and `routes.txt`, and the settings in `internal/config/proxy.go`.
- The OpenAPI document omits three path parameter declarations. See `docs/olist-api.md`.
- Choice: the attempt loop (budget, retry, token renewal) is in `internal/proxy`, because D0037 gives the token interface to the proxy.
- Choice: the proxy refuses a response that holds the access token in its body or in a forwarded header.
- Choice: a `401`, `403` or `5xx` with `X-RateLimit-Remaining: 0` is a limit response (D0032).
- Tests use fakes in `synctest` bubbles (virtual time) and an injected jitter. One test uses `httptest` servers. No real endpoint was called.
- Rebased onto `dev` with 0006 in it. One conflict in `internal/config/config.go`: kept both sides. The gate passed.

## Follow-ups
- 0009: the handler has no caller authentication. A middleware must check the service bearer token (D0038), then remove `Authorization` before it calls the proxy. The proxy answers `400` to a request that still has the header. The acceptance criteria of 0009 do not name this check.
- 0009: write the adapters in `cmd/gateway`. `proxy.Accounts` needs a storage lookup by slug that opens no secret and maps "not found" to `proxy.ErrAccountNotFound`. `proxy.TokenSource` must map `oauth.ErrNotAuthorized` and `oauth.ErrReauthorizationRequired` to `proxy.ErrNotAuthorized`.
- 0007: implement `Rejected` (see `## Result`).
- 0009: the server `WriteTimeout` must be above `GATEWAY_REQUEST_TIMEOUT` (default `1m`). `gateway serve` (0006) sets `30s`.
- 0009: the proxy writes no log. The causes of `internal_error`, `token_unavailable` and transport failures are lost. Add a logger or observer with the metrics.
- 0009: mount the handler on `proxy.PathPrefix` with no method in the pattern, so that other methods get the typed `405`. `http.ServeMux` redirects an unclean path before the handler sees it; the new path goes through all checks.
- Coordinator: decide if sensitive routes, for example `/usuarios`, stay in the allowlist.
- v0.2: move the attempt loop to a package that the sync engine can also use.

## Result
### Handler

`proxy.New(proxy.Options) (http.Handler, error)` serves `GET /v1/accounts/{slug}/{route}`. Required options: `Accounts`, `Tokens`, `Client` (`*olist.Client`), `Budgets` (`*ratelimit.Registry`), `Retry` (`proxy.RetryPolicy`), `Timeout`. `Jitter` is optional.

Wiring:

```go
client, err := olist.New(olist.Config{BaseURL: c.APIURL, Timeout: c.Proxy.UpstreamTimeout, MaxResponseBytes: c.Proxy.MaxResponseBytes})
budgets, err := ratelimit.NewRegistry(c.Proxy.Budget)
handler, err := proxy.New(proxy.Options{Accounts: a, Tokens: t, Client: client, Budgets: budgets, Retry: c.Proxy.Retry, Timeout: c.Proxy.RequestTimeout})
```

### Interfaces to implement

```go
type Accounts interface {
	BySlug(ctx context.Context, slug string) (accounts.Account, error) // any status; unknown slug: ErrAccountNotFound
}

type TokenSource interface {
	Token(ctx context.Context, accountID string) (string, error) // needs authorization: ErrNotAuthorized
	Rejected(ctx context.Context, accountID, token string) error // Olist answered 401 to this token
}
```

`Rejected` is called at most once for each caller request. The proxy then calls `Token` again and sends one more attempt. `Rejected` must not let the next `Token` return the same token if a different one can be obtained. Many requests can report the same token at the same time. The second `401` is not reported.

### Behavior

- Each upstream attempt calls `Acquire` and `Observe`, and releases the slot before a pause.
- A limit response, a `5xx`, a transport error and a timeout can be retried, `Retry.Attempts` attempts in total. The one retry after a `401` is extra.
- The pause is the larger of the backoff (half fixed, half random) and `Retry-After`. A pause that passes the request deadline ends the request at once.
- `2xx` and other `4xx` responses pass through with status, body, `Content-Type` and `X-RateLimit-*`.
- Only `Accept` goes to Olist from the caller headers. The query string goes unchanged; `access_token`, `#` and malformed strings are refused.
- Errors are `{"error":{"code":"...","message":"..."}}` with fixed text:

| code | status |
| --- | --- |
| `invalid_request` | 400 |
| `permission_denied` | 403 |
| `account_not_found`, `route_not_allowed` | 404 |
| `method_not_allowed` | 405 |
| `account_not_authorized` (account not active, or no token) | 409 |
| `rate_limited` | 429 |
| `internal_error` | 500 |
| `credential_rejected`, `upstream_unavailable`, `upstream_invalid_response`, `response_too_large` | 502 |
| `token_unavailable`, `request_canceled` | 503 |
| `upstream_timeout` | 504 |

`Retry-After` is set when the wait is known.

### Settings

| variable | default |
| --- | --- |
| `GATEWAY_BUDGET_PER_MINUTE` | `30` |
| `GATEWAY_BUDGET_BURST` | `3` |
| `GATEWAY_BUDGET_MAX_CONCURRENT` | `2` |
| `GATEWAY_BUDGET_RESERVE` | `10` |
| `GATEWAY_BUDGET_MAX_BLOCK` | `2m` |
| `GATEWAY_RETRY_ATTEMPTS` | `3` |
| `GATEWAY_RETRY_BASE_DELAY` | `500ms` |
| `GATEWAY_RETRY_MAX_DELAY` | `10s` |
| `GATEWAY_REQUEST_TIMEOUT` | `1m` |
| `GATEWAY_UPSTREAM_TIMEOUT` | `20s` |
| `GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES` | `10485760` |

`config.Load` rejects a malformed value. The constructors reject a value out of range.

### Allowlist

`internal/proxy/routes.txt`, 88 routes. Regenerate it with `OLIST_SPEC=/absolute/path/swagger.json go generate ./internal/proxy`. See `docs/olist-api.md` "Route allowlist of the gateway".

### Known gaps

- A `503` with `Retry-After` delays only its own request, not the other requests of the account.
- When the attempts end on a limit response with no `Retry-After`, the error has no `Retry-After`.
- A `Retry-After` longer than `GATEWAY_BUDGET_MAX_BLOCK` stops other requests of the account only for the maximum block.
- The gateway does not check query parameter names.
