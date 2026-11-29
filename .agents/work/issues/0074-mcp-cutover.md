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

Taken from the original 0060 criteria that 0060 did not cover (P0060-1). 0060 delivered the descriptors (orders, order items, contacts, products) and the pure compiler in `internal/query/{descriptor,read_model,plan,compile}.go`.

- [ ] The table lookup of the descriptors comes from the sync registry (0069); `replica.CheckRelations` runs at startup with the descriptor relations and fails fast.
- [ ] Warm path: a read over covered data makes zero upstream calls; a test asserts the call count. The answer is always computed by the compiled SQL.
- [ ] Cold path: a list whose coverage is missing or older than the sync interval refuses with `data_not_ready`, `retry_after` and a narrowing hint, and registers the demand. A known-ID read loads that record through the normal ingestion path, then executes in a new read snapshot. Never partial rows.
- [ ] Runtime limits (D0066): `statement_timeout`, request deadline, upstream-call cap and encoded-byte cap. Tests per credential.
- [ ] The cursor is bound to account, query and grant; a coverage-generation change invalidates it.
- [ ] One read tool is published with a schema cut by the module grant (0073). The invoice descriptor gives `document_url` (D0068).
- [ ] The 11 legacy tools, `internal/query/agent.go` and `internal/mcp/erp_read.go` are deleted in the last commit, after the new tool passes parity on orders, contacts and products.
- [ ] Tests: warm/cold equality per entity; refusal of an incomplete list; module refusal; two accounts with equal Olist IDs; fixed filters; page boundary after child fan-out; execution under the reader role. `EXPLAIN` checks for the declared access paths, recorded in the log.

## Log

## Follow-ups

## Result
