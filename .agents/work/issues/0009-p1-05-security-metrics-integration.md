# 0009: P1-05 Security, metrics and integration tests

- status: open
- agent: -
- branch: issue/0009-security-integration
- depends-on: 0008
- touches: internal/telemetry, tests/integration, internal/proxy, cmd/gateway, scripts/
- docs: TESTING.md, ARCH.md
- decision-ids: D0081-D0090

## Goal
Metrics, health and readiness, graceful shutdown, and the integration suite. See `PLAN.md` sections 6.3 and 6.2 (tests list).

## Acceptance criteria
- [ ] `slog` logs and metrics for requests, latency, 429, budget wait, refresh and connection state. No tokens or payloads in logs.
- [ ] `/healthz` and `/readyz`. Readiness does not need all six accounts authorized.
- [ ] Graceful shutdown.
- [ ] `tests/integration` (build tag `integration`) covers: six fake accounts with the same external IDs; refresh under concurrency; restart with stored tokens; 401, 403, 429, 5xx, timeout; failed write after refresh; SSRF and traversal; cancellation; no credentials in logs.
- [ ] `scripts/integration` added and listed in `TESTING.md`.

## Notes
none

## Log
- Not started.

## Follow-ups
- none

## Result
