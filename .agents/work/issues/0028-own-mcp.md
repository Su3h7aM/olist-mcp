# 0028: Own MCP server for agents (reads)

- status: open
- agent: -
- branch: issue/0028-mcp
- depends-on: 0026, 0027
- touches: internal/mcp/ (new), cmd/gateway, tests/integration
- docs: ARCH.md (MCP), README

## Goal
Phase E of `PLAN.md`: the MCP designed for agents, on the replica, with the Gateway credential and policy.

## Acceptance criteria
- [ ] Short SDK spike (official Go MCP SDK or alternative); dependency proposal to the coordinator before adding it.
- [ ] Streamable HTTP on the api listener; Gateway credential; tool list filtered by grant.
- [ ] Agent tools for orders, customers and products: search, detail, relations, simple aggregates; labels; accounts, filters and completeness in every result; size limits; `readOnlyHint`.
- [ ] Same policy layer and access log as the mirror. Isolation tests.
- [ ] Gate green.

## Log

## Follow-ups

## Result
