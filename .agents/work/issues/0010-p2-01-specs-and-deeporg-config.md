# 0010: P2-01 Six account specs and DeepORG configuration

- status: open
- agent: -
- branch: issue/0010-specs
- depends-on: 0002, 0008
- touches: deeporg/, cmd/ or scripts/ (spec generator)
- docs: ARCH.md, docs/spike.md
- decision-ids: D0091-D0100

## Goal
Generate one spec per account from one canonical spec, with a fixed internal route and a stable namespace. See `PLAN.md` section 7.

## Acceptance criteria
- [ ] Generator is deterministic. Output is committed and checked by the gate.
- [ ] Six specs (or the fixture count in tests) with distinct base URLs and no operation ID collision.
- [ ] Only GET operations for pedidos, contatos, produtos e estoque. Others documented as skipped.
- [ ] OAuth schemes removed from the generated specs. Service bearer only.
- [ ] Roles: reader for six accounts; test role for one account.

## Notes
Depends on the canonical spec (0004, or a minimal spec written from official docs).

## Log
- Not started.

## Follow-ups
- none

## Result
