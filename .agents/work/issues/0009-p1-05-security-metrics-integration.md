# 0009: P1-05 Security, metrics and integration tests

- status: done
- agent: sonnet
- branch: issue/0009-security-integration
- depends-on: 0008 (merged), 0007 (for the final wiring of refresh and `Rejected`)
- touches: internal/telemetry, internal/server (new: mux, middleware, listeners), tests/integration, internal/proxy (logging hooks only), internal/config (additive), cmd/gateway, scripts/integration, TESTING.md (integration row and layer text)
- docs: TESTING.md, ARCH.md

## Goal
Metrics, health and readiness, graceful shutdown, and the integration suite. See `PLAN.md` sections 6.3 and 6.2 (tests list).

## Acceptance criteria
- [x] `slog` logs and metrics for requests, latency, 429, budget wait, refresh and connection state. No tokens or payloads in logs.
- [x] `/healthz` and `/readyz`. Readiness does not need all six accounts authorized.
- [x] Graceful shutdown.
- [x] `tests/integration` (build tag `integration`) covers: six fake accounts with the same external IDs; refresh under concurrency; restart with stored tokens; 401, 403, 429, 5xx, timeout; failed write after refresh; SSRF and traversal; cancellation; no credentials in logs.
- [x] `scripts/integration` added and listed in `TESTING.md`.

## Notes
Read D0011, D0037 and D0038 (listeners, service bearer, metrics, logs). Follow-ups from 0008 that belong here:

1. Service authentication middleware in front of the proxy (D0038); it removes `Authorization` before the proxy runs.
2. Server timeouts: the internal listener's `WriteTimeout` must be above `GATEWAY_REQUEST_TIMEOUT`; derive it from that setting instead of a second constant.
3. Adapters in `cmd/gateway` (or a small wiring package): account lookup by slug that opens no secret (add a storage method that reads `accounts` only), and the mapping of `oauth.ErrNotAuthorized` / `oauth.ErrReauthorizationRequired` to `proxy.ErrNotAuthorized`. `oauth.Manager.Rejected(ctx, accountID, rejectedToken)` comes with 0007.
4. Logs (D0038): the proxy must report the cause of internal, token and transport failures to the logger without tokens. Add a small hook or logger option to `proxy.Options`; do not change the proxy's policy.
5. `classify` in `internal/proxy/fetch.go` calls `time.Now()` for `Retry-After`; pass the clock through `Options` instead.

Order of work: build `internal/telemetry`, `internal/server` (mux construction, middleware, two listeners, graceful shutdown of both), health/readiness, logging and the integration suite against fakes first. Issue 0007 (agent "terra") works in parallel in internal/oauth, internal/storage and starts the refresh loop in `gateway serve`; do the final wiring in `cmd/gateway` after 0007 is in `dev` (rebase, then wire). If you are done with everything else and 0007 is not merged yet, report back and wait.

Integration tests (build tag `integration`) start the real handler stack with a fake Olist (`tests/mockolist` or `httptest`) and a fake Keycloak, PostgreSQL from `GATEWAY_TEST_DSN` (skip with a message without it).

## Log
- The coordinator accepted P0009-1 option B. The OAuth refresh hook reports one result per refresh. The gateway counts each result by account slug.
- The coordinator chose an unexpired access token as the fallback for a temporary refresh failure. An expired token returns `ErrRefreshUnavailable`.
- D0039 maps temporary refresh failures to `upstream_unavailable` and authorization failures to `account_not_authorized`. The adapter has a table test.
- The pool uses `GATEWAY_POOL_MAX_CONNS` (default 16). The callback write timeout covers the refresh client timeout, retries and a margin. The internal listener uses the request timeout plus a margin.
- `scripts/lint` runs `go vet -tags integration ./...`. The integration tests use the real refresh manager and a fake provider.
- The gate and integration suite passed with PostgreSQL 18 and fake services. The suite covers concurrent refresh, a rejected token, a second 401, invalid grants, provider 5xx and timeout, failed token writes, restart and the idle refresh loop.
- Rebased onto `dev`; resolved proxy and proposal conflicts. Focused proxy, gateway, OAuth and command tests passed.
- Started. Rebased onto `dev` (D0039).
- Done, independent of 0007: `internal/telemetry` (metrics, safe error descriptions, logger), proxy report hook and clock, account lookup without secrets, `internal/server`, listener and token settings, `internal/gateway` wiring against an `Authorizer` interface, integration suite for all scenarios that need no refresh, `scripts/integration`, `TESTING.md`.
- Not wired yet: `cmd/gateway serve` still serves only the callback (now on `GATEWAY_CALLBACK_LISTEN_ADDR`).
- Security: the internal listener uses no `http.ServeMux`, against the 0008 note. The mux redirects `/v1/accounts/empresa_01/pedidos/../../empresa_02/pedidos` to the path of `empresa_02`; a client that follows the redirect reads another account (goal G2). The proxy now gets each path unchanged and refuses it.
- D0039 needs a proxy change: new `proxy.ErrTemporary` maps to `upstream_unavailable`.
- The gateway logger writes each error value as a description without its text (D0038). This also covers the raw errors that the in-progress 0007 code logs. The description drops the reason text of a temporary refresh failure.
- Outside `touches`: new package `internal/gateway` (wiring, shared by the command and the tests), `accounts.Statuses()`, `internal/storage/accounts.go` (coordination with 0007).
- Proposal P0009-1: refresh metrics need a hook in `internal/oauth`. Open.
- The secret search of the suite was checked: with a temporary log of the query and of `Authorization`, the tests failed.
- Blocked: 0007 is not in `dev`.

Remaining steps after 0007 is in `dev`:

1. Rebase. 0007 moves the backoff to `internal/retry`; expect conflicts in `internal/proxy` (`fetch.go`, `proxy.go`, `proxy_test.go`). Keep the report hook, the clock and `h.classify`.
2. `internal/gateway`: build the OAuth manager there (also for `account authorize`), map `oauth.ErrRefreshUnavailable` to `proxy.ErrTemporary`, run `RunRefreshLoop` inside `Gateway.Serve` and wait for it, add the refresh settings of 0007.
3. `cmd/gateway serve`: `telemetry.NewLogger` on stderr (also `slog.SetDefault`), `gateway.New`, restore the default signal action after the first signal, remove `callbackMux`.
4. `tests/integration`: delete `pending_refresh_test.go` (temporary `Rejected` that does nothing) and use the real manager. Add: one refresh under concurrency; one refresh and retry after `401`; second `401`; `invalid_grant`; token endpoint `5xx` and timeout (account stays `active`, `upstream_unavailable`); failed write after refresh (a database trigger) gives `reauthorization_required`; restart with an expired access token; refresh loop for an idle account.
5. Refresh metric, as P0009-1 decides.
6. `## Result`, `status: done`, `scripts/gate`, `scripts/integration` with a PostgreSQL 18 container.

## Follow-ups
- A graceful shutdown waits up to the write timeout of the internal listener (`GATEWAY_REQUEST_TIMEOUT` plus 10 s, 70 s by default). The container stop timeout must be longer (deployment issue).
- Operators who set `GATEWAY_LISTEN_ADDR` for the callback must move the value to `GATEWAY_CALLBACK_LISTEN_ADDR`.

## Result
Run `gateway migrate`, register and authorize accounts with `gateway account`, then run `gateway serve`. Set `GATEWAY_DATABASE_URL_FILE`, `GATEWAY_KEY_FILE` and `GATEWAY_SERVICE_TOKEN_FILE` to secret files. Set `GATEWAY_METRICS_TOKEN_FILE` to enable metrics. Use `GATEWAY_LISTEN_ADDR` for the private API listener and `GATEWAY_CALLBACK_LISTEN_ADDR` for the callback listener. Set `GATEWAY_REDIRECT_URL` to the public callback URL. The default pool limit is 16; use `GATEWAY_POOL_MAX_CONNS` to change it.

OAuth settings: `GATEWAY_AUTHORIZATION_URL`, `GATEWAY_TOKEN_URL`, `GATEWAY_API_URL`, `GATEWAY_STATE_TTL`, `GATEWAY_PKCE`, `GATEWAY_REFRESH_ACCESS_MARGIN`, `GATEWAY_REFRESH_DEADLINE_MARGIN`, `GATEWAY_REFRESH_INTERVAL`, `GATEWAY_REFRESH_ATTEMPTS`, `GATEWAY_REFRESH_BASE_DELAY` and `GATEWAY_REFRESH_MAX_DELAY`.

Proxy settings: `GATEWAY_BUDGET_PER_MINUTE`, `GATEWAY_BUDGET_BURST`, `GATEWAY_BUDGET_MAX_CONCURRENT`, `GATEWAY_BUDGET_RESERVE`, `GATEWAY_BUDGET_MAX_BLOCK`, `GATEWAY_RETRY_ATTEMPTS`, `GATEWAY_RETRY_BASE_DELAY`, `GATEWAY_RETRY_MAX_DELAY`, `GATEWAY_REQUEST_TIMEOUT`, `GATEWAY_UPSTREAM_TIMEOUT` and `GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES`.

The private listener serves `/v1/accounts/{slug}/{route}` with the service bearer, `/healthz`, `/readyz` and `/metrics` with the metrics bearer. The callback listener serves the path in `GATEWAY_REDIRECT_URL`. The refresh loop stops before the pool closes.

Metrics: `gateway_requests_total`, `gateway_request_duration_seconds`, `gateway_upstream_attempts_total`, `gateway_token_refresh_total`, `gateway_account_scrape_success`, `gateway_account_state`, `gateway_upstream_limit_responses_total`, `gateway_budget_waits_total` and `gateway_budget_wait_seconds_total`. Request log fields are `request_id`, `route`, `account`, `status`, `attempts`, `duration_ms`, `code` and, on failure, `cause`. Logs do not include credentials, query strings or payloads.
