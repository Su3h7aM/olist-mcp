# 0100: MCP read: child collections stay answerable, errors name the field

- status: in-progress
- agent: agent-2
- branch: issue/0100-read-fixes
- depends-on: -
- touches: internal/query (extent, compile, errors), internal/mcp/typed_read.go, internal/storage/migrations (041 only if needed), tests
- docs: the MCP docs page for `read`

## Goal

Pilot, 2026-11-30: `read {"entity":"orders","fields":["id","status","amount"],"include":[{"relation":"items","fields":["quantity","unit_price"],"limit":3}],"limit":1}` returns `data_not_ready`, while the same read without `include` works. Cause (`internal/query/extent.go` `proveRelations`): a list read that includes a child collection needs every parent row to have `detail_checked_at` within `spec.Interval` (15 minutes for orders). On the pilot 380 of 425 orders are older, so the read never answers. This contradicts D0072 (a list read stays answerable while its resource syncs) and makes nested reads unusable for agents.

Second defect: an invalid field or filter returns only "Use fields and filters listed for the selected resource." An agent cannot see which argument is wrong.

## Acceptance criteria

- [x] A list read with child includes answers from the replica when each parent's detail has loaded once and is not pending. Detail age alone never blocks a list read (D0072). The response still tells the caller how fresh the data is, in the way D0072 already defines for root lists; reuse it, do not add a second mechanism.
- [x] A known-ID read keeps its current freshness rule (load on demand when stale).
- [x] The same rule holds for every child collection (order items, invoice items and installments, product children, CRM children, and the groups that 0102 to 0107 add), because it comes from the registry, not from a list of resources.
- [ ] `invalid_arguments` names the entity, the argument path (for example `include[0].fields[1]`) and the allowed values when the list is short. No internal names, SQL or replica details (D0058).
- [ ] Tests: unit tests for the rule; integration test that reproduces the pilot case (old `detail_checked_at`, list with include) and passes; a test for each new error form.
- [ ] `mise run gate` and `mise run integration` green.

## Notes

- Read D0058, D0064, D0066, D0067, D0072, D0073 and `internal/query/extent.go`, `internal/query/execute.go`.
- If D0072 does not cover child collections clearly, write a proposal with your rule and implement it; the coordinator decides fast.
- Migration number 041 is yours if you need one.

## Log

- P0100-1 records how the issue applies D0072 to owned collections. Root list freshness and paging continue to use the last complete observation. D0058 keeps freshness metadata out of the public response.
- XERJ located the detail checks and validation in `olistmcp-src internal/query/extent.go:114`, `olistmcp-src internal/query/read.go:93`, `olistmcp-src internal/replica/read_schema.go:70`, `olistmcp-src internal/query/plan.go:70` and the fixture in `olistmcp-src tests/integration/mcp_test.go:122` (index `f6a5d257235c`, checked against workspace base `e1bb02fde5af`). The index reported stale. The checked-out files supplied the current definitions.
- The focused old-order integration test first returned `data_not_ready`. It passed with the registry rule and also rejects a pending or absent detail outside the requested page. The stale known-ID check made one call to the fake Olist server. No migration was needed.
