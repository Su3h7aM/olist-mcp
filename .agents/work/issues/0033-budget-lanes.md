# 0033: Budget lanes per account: read and write limits, priorities

- status: open
- agent: -
- branch: issue/0033-budget-lanes
- depends-on: -
- touches: internal/ratelimit, internal/olist, internal/gateway, cmd/gateway
- docs: ARCH.md (Budget)

## Goal
The Olist budget of an account is shared with other apps. Background sync must never starve live requests or writes (ARCH.md, Budget; G4). Extend the current per-account budget.

## Acceptance criteria
- [ ] Separate read and write limits per account (Olist counts them separately), plus the short limit (about 4 per second) shared by both.
- [ ] Priority lanes: live requests and writes first, read-through next, background sync last. A waiting higher lane is served before a lower one.
- [ ] A cap on the share of the read budget that sync may use, configurable.
- [ ] The minute limit learned from Olist responses (existing behavior) and `Retry-After` keep working for every lane.
- [ ] Callers pass the lane explicitly; the live proxy uses the live lane. Existing proxy behavior unchanged.
- [ ] Unit tests with a fake clock: priority order, sync cap, no starvation of live under constant sync load, context cancel while waiting, race detector clean.
- [ ] Gate green.

## Notes
Read `internal/ratelimit` and its callers first; reshape it, do not add a parallel limiter. One Gateway process owns the budget (ARCH.md).

## Log

## Follow-ups

## Result
