# 0074: The MCP read tool runs on the compiler; the old evaluators go

- status: open
- agent: -
- branch: issue/0074-mcp-cutover
- depends-on: 0060, 0071, 0073
- touches: internal/mcp, internal/query, internal/gateway (startup checks), tests
- docs: ARCH.md (MCP; coordinator)

## Goal

Second half of 0060 (P0060-1): publish the typed read tool whose schema is cut by the module grant, call `replica.CheckRelations` at startup with the descriptor relations, add the invoice `document_url` field (D0068), and delete the hand-written evaluators and tools (`internal/query/agent.go`, `internal/mcp/erp_read.go`, the 11 tools) once parity and isolation tests pass.

## Acceptance criteria

- [ ] Taken from 0060's original criteria for the tool, the demand plan, `data_not_ready`, the cursor and the deletion of the old paths. The coordinator completes this list when 0060 merges.

## Log

## Follow-ups

## Result
