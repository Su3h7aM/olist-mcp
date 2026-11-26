# 0009: P1-05 Security, metrics and integration tests

- status: open
- agent: sonnet
- branch: issue/0009-security-integration
- depends-on: 0008 (merged), 0007 (for the final wiring of refresh and `Rejected`)
- touches: internal/telemetry, internal/server (new: mux, middleware, listeners), tests/integration, internal/proxy (logging hooks only), internal/config (additive), cmd/gateway, scripts/integration, TESTING.md (integration row and layer text)
- docs: TESTING.md, ARCH.md

## Goal
Metrics, health and readiness, graceful shutdown, and the integration suite. See `PLAN.md` sections 6.3 and 6.2 (tests list).

## Acceptance criteria
- [ ] `slog` logs and metrics for requests, latency, 429, budget wait, refresh and connection state. No tokens or payloads in logs.
- [ ] `/healthz` and `/readyz`. Readiness does not need all six accounts authorized.
- [ ] Graceful shutdown.
- [ ] `tests/integration` (build tag `integration`) covers: six fake accounts with the same external IDs; refresh under concurrency; restart with stored tokens; 401, 403, 429, 5xx, timeout; failed write after refresh; SSRF and traversal; cancellation; no credentials in logs.
- [ ] `scripts/integration` added and listed in `TESTING.md`.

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
- Not started.

## Follow-ups
- none

## Result
