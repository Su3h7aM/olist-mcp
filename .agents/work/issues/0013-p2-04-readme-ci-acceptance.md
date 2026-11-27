# 0013: P2-04 README, runbooks, CI and v0.1 acceptance

- status: open
- agent: -
- branch: issue/0013-acceptance
- depends-on: 0012
- touches: README.md, docs/, TESTING.md, scripts/gate
- docs: README.md, TESTING.md

## Goal
Document v0.1 use and close the acceptance list. See `PLAN.md` section 7 (acceptance) and P2-04.

## Acceptance criteria
- [ ] README: six-account registration, authorization, MCP connection, diagnosis and revocation.
- [ ] `docker compose up -d --build` starts the three services.
- [ ] `compose config` and secret scanning added to the gate.
- [ ] Every v0.1 acceptance criterion in `PLAN.md` marked with evidence or marked not met.

## Notes
- 2026-11-27: rescoped by D0050 and D0051: the pilot covers sync, mirror, MCP and writes on one real account, then the six.
none

## Log
- Not started.

## Follow-ups
- none

## Result
