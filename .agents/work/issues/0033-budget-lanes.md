# 0033: Budget lanes per account: read and write limits, priorities

- status: done
- agent: -
- branch: issue/0033-budget-lanes
- depends-on: -
- touches: internal/ratelimit, internal/olist, internal/gateway, cmd/gateway, internal/proxy, internal/config
- docs: ARCH.md (Budget)

## Goal
The Olist budget of an account is shared with other apps. Background sync must never starve live requests or writes (ARCH.md, Budget; G4). Extend the current per-account budget.

## Acceptance criteria
- [x] Separate read and write limits per account (Olist counts them separately), plus the short limit (about 4 per second) shared by both.
- [x] Priority lanes: live requests and writes first, read-through next, background sync last. A waiting higher lane is served before a lower one.
- [x] A cap on the share of the read budget that sync may use, configurable.
- [x] The minute limit learned from Olist responses (existing behavior) and `Retry-After` keep working for every lane.
- [x] Callers pass the lane explicitly; the live proxy uses the live lane. Existing proxy behavior unchanged.
- [x] Unit tests with a fake clock: priority order, sync cap, no starvation of live under constant sync load, context cancel while waiting, race detector clean.
- [x] Gate green.

## Notes
Read `internal/ratelimit` and its callers first; reshape it, do not add a parallel limiter. One Gateway process owns the budget (ARCH.md).

## Log

- Investigated the limiter. The live caller is in `internal/proxy` and settings are in `internal/config`; both need changes outside `touches:`.
- The current limiter takes a concurrency slot before waiting for a token. Priority must cover both slots and tokens to prevent sync from holding all slots. No limiter changes are complete.
- Baseline `timeout 120s mise exec -- go test -race ./internal/ratelimit ./internal/proxy ./internal/config` passed. XERJ identified `internal/ratelimit/budget.go:62` and `internal/proxy/fetch.go:72`; both were checked in this checkout. The Olist and peer searches did not return relevant rate-limit passages.
- The coordinator added `internal/proxy` and `internal/config` to the scope. The existing registry wiring can stay in place. No changes are planned in `cmd/gateway`.
- XERJ confirmed the admission and response paths in `olistmcp-src internal/ratelimit/budget.go:62`, `olistmcp-src internal/ratelimit/observe.go:50`, and `olistmcp-src internal/proxy/fetch.go:72` (each at `01a6c65d3799`). `olistmcp-agents work/issues/0015-short-olist-limit.md:16` (same commit) led to the short-limit evidence in `docs/olist-api.md:104`. The Olist OpenAPI and peer corpora had no relevant passages for these headers.
- The focused race tests passed five runs. `mise run gate` reported `gate: passed`. `mise run integration` passed against PostgreSQL 18 in 37.332 s.

## Follow-ups

## Result

The account budget grants the concurrency slot and rate capacity together. Live reads and writes share first priority, followed by read-through reads and then sync. Live reads and writes of equal priority use arrival order when both can start. The shared short limit permits four starts in a rolling second. Requests already in flight keep their slots until release.

Use the same `ratelimit.Lane` in `Acquire` and `Observe`. The proxy uses `LaneLive`. Successful responses update that request's minute quota. The reserve applies to its quota. A limit response still blocks the account and uses `Retry-After` when present.

`GATEWAY_BUDGET_PER_MINUTE` remains the read ceiling and defaults to 30. `GATEWAY_BUDGET_WRITE_PER_MINUTE` sets the separate write ceiling and defaults to 20. `GATEWAY_BUDGET_SYNC_PERCENT` accepts integers from 1 through 100 and defaults to 25. That percentage limits the sustained sync rate as a share of the effective read rate, with one sync start available after idle time. Sync also uses the shared read quota.
