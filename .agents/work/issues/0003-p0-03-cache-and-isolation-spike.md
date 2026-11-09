# 0003: P0-03 Cache and isolation spike

- status: open
- agent: -
- branch: issue/0003-cache-spike
- depends-on: 0002
- touches: deeporg/, tests/mockolist/, docs/spike.md
- docs: docs/spike.md, ARCH.md
- decision-ids: D0021-D0030

## Goal
Measure the DeepORG response cache with the fake Olist server. Confirm account isolation, role isolation and upstream call counts. Decide the final cache setting. See `PLAN.md` section 5 and P0-03.

## Acceptance criteria
- [ ] Repeated named query inside the TTL: upstream call count drops. Recorded cold and warm counts.
- [ ] Two accounts with identical IDs do not share cache entries.
- [ ] Two roles, one allowed to one account only, do not share entries.
- [ ] Anonymous query: confirmed not cached.
- [ ] Final setting recorded in `.agents/DECISIONS.md` (D0021 follow-up): global TTL or cache disabled.

## Notes
- Source facts already verified: D0021.
- Per-resource TTL is not available in v3.23.1. Do not promise it.

## Log
- Not started.

## Follow-ups
- none

## Result
