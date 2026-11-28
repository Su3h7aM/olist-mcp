# 0028: Own MCP server for agents (reads)

- status: in-progress
- agent: agent-3
- branch: issue/0028-mcp
- depends-on: 0026, 0027, 0034
- touches: internal/mcp/ (new), cmd/gateway, tests/integration
- docs: ARCH.md (MCP), README

## Goal
Phase E of `PLAN.md`: the MCP designed for agents, on the replica, with the Gateway credential and policy.

## Acceptance criteria
- [ ] Use the MCP implementation decided after the spike (0034).
- [ ] Streamable HTTP on the api listener; Gateway credential; tool list filtered by grant.
- [ ] Agent tools for orders, customers and products: search, detail, relations, simple aggregates; labels; accounts, filters and completeness in every result; size limits; `readOnlyHint`.
- [ ] Same policy layer and access log as the mirror. Isolation tests.
- [ ] Gate green.

## Log

- Checked `mcp-go go-sdk/mcp/streamable.go:147` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`) against SDK `v1.8.0`. The release licence describes the transition to Apache-2.0, with MIT for contributions that retain it and CC-BY-4.0 for non-spec documentation.
- The transport uses the existing API authentication and observer. The API assembly is in `internal/gateway`, and listener routing is in `internal/server`.

## Follow-ups

## Result
