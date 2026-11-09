# 0011: P2-02 Cache, RBAC, authenticated MCP and tests

- status: open
- agent: -
- branch: issue/0011-mcp-rbac
- depends-on: 0003, 0010
- touches: deeporg/, tests/integration
- docs: docs/spike.md, ARCH.md
- decision-ids: D0101-D0110

## Goal
Enable the cache for the reads that qualify, enforce RBAC per account, and expose MCP with authentication. See `PLAN.md` section 7.

## Acceptance criteria
- [ ] Cache setting matches the final decision from 0003.
- [ ] A restricted role cannot query another account by catalog, cache or GraphQL.
- [ ] MCP endpoint requires authentication. Admin, config and mutation tools are disabled.
- [ ] `initialize`, tool discovery, and per-account queries work. Pagination and incomplete results are reported.

## Notes
none

## Log
- Not started.

## Follow-ups
- none

## Result
