# 0100: MCP read: child collections stay answerable, errors name the field

- status: done
- agent: agent-2
- branch: issue/0100-read-fixes
- depends-on: -
- touches: internal/query (extent, compile, errors), internal/mcp/typed_read.go, internal/storage/migrations (041 only if needed), tests
- docs: the MCP docs page for `read`

## Goal

Pilot, 2026-11-30: `read {"entity":"orders","fields":["id","status","amount"],"include":[{"relation":"items","fields":["quantity","unit_price"],"limit":3}],"limit":1}` returns `data_not_ready`, while the same read without `include` works. Cause (`internal/query/extent.go` `proveRelations`): a list read that includes a child collection needs every parent row to have `detail_checked_at` within `spec.Interval` (15 minutes for orders). On the pilot 380 of 425 orders are older, so the read never answers. This contradicts D0072 (a list read stays answerable while its resource syncs) and makes nested reads unusable for agents.

Second defect: an invalid field or filter returns only "Use fields and filters listed for the selected resource." An agent cannot see which argument is wrong.

## Acceptance criteria

- [x] A list read with child includes answers from the replica when each parent's detail has loaded once and is not pending. Detail age alone never blocks a list read (D0072). Use the D0072 list generation for paging.
- [x] A known-ID read keeps its current freshness rule (load on demand when stale).
- [x] The same rule holds for every child collection (order items, invoice items and installments, product children, CRM children, and the groups that 0102 to 0107 add), because it comes from the registry, not from a list of resources.
- [x] `invalid_arguments` names the entity, the argument path (for example `include[0].fields[1]`) and the allowed values when the list is short. No internal names, SQL or replica details (D0058).
- [x] Tests: unit tests for the rule; integration test that reproduces the pilot case (old `detail_checked_at`, list with include) and passes; a test for each new error form.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- Read D0058, D0064, D0066, D0067, D0072, D0073 and `internal/query/extent.go`, `internal/query/execute.go`.
- If D0072 does not cover child collections clearly, write a proposal with your rule and implement it; the coordinator decides fast.
- Migration number 041 is yours if you need one.

## Log

- P0100-1 records how the issue applies D0072 to owned collections. Root list freshness and paging continue to use the last complete observation. D0058 keeps freshness metadata out of the public response.
- XERJ located the detail checks and validation in `olistmcp-src internal/query/extent.go:114`, `olistmcp-src internal/query/read.go:93`, `olistmcp-src internal/replica/read_schema.go:70`, `olistmcp-src internal/query/plan.go:70` and the fixture in `olistmcp-src tests/integration/mcp_test.go:122` (index `f6a5d257235c`, checked against workspace base `e1bb02fde5af`). The index reported stale. The checked-out files supplied the current definitions.
- The focused old-order integration test first returned `data_not_ready`. It passed with the registry rule and also rejects a pending or absent detail outside the requested page. The stale known-ID check made one call to the fake Olist server. No migration was needed.
- Argument errors identify the root entity and indexed path. Field, filter, enum and relation choices come from the read model and applicable grants. The message lists up to eight allowed values. A larger list points to the read schema. XERJ located the schema and MCP response path at `olistmcp-src internal/query/read_schema.go:111` and `olistmcp-src internal/mcp/typed_read.go:41` (checked at workspace base `e1bb02fde5af`). Nesting, malformed arguments and grant limits passed the MCP integration test with the race detector.
- Review rework applies the same presence and pending check to all list detail observations. Adding a child include does not change the check for a detail-only field. Reference includes check the observation that writes the parent foreign key and prove target observations as needed. The receipt check uses the parent detail refresh interval for list reads and keeps the existing known-ID limit.
- Integration tests cover the extent predicates because they execute SQL. They cover old order references, service-order equipment, detail-only fields with and without includes, pending nested targets, and the separate receipt interval. XERJ located the service-order projection and receipt stage in `olistmcp-src internal/replica/registry_l.go:22`, `olistmcp-src internal/replica/registry_g.go:9` and `olistmcp-src internal/sync/detail_refresh.go:9`, checked in base `e1bb02fde5af`.
- The re-check reproduced a pending deposit returning null and silently dropping the row with `match:true`. Both now return `data_not_ready`. An old loaded detail returns the deposit in both modes. The receipt test verifies that a 30-minute observation passes and a two-hour observation fails. XERJ located the write paths at `olistmcp-src internal/replica/order_references.go:20`, `olistmcp-src internal/replica/registry_l.go:55`, `olistmcp-src internal/replica/financial_accounts.go:102`, `olistmcp-src internal/replica/invoices.go:50` and `olistmcp-src internal/replica/foundations.go:157`. The checked-out stores, including the shared finance and category stores, define the reference metadata.

- On `400b71162271`, the gate passed and the full integration suite failed in `TestJobsShutdownRollsBackActiveCheckpoint` with an extra context deadline error. After the rebase onto `28d0bd030502`, the gate passed and the full integration retry passed in 536.691 seconds under the shared lock against a disposable local database.
- The second re-check found four invoice keys and the cash-entry category absent from their list records in the pinned OpenAPI. The list stores and registry now use the same reference flags. The registry test checks every declared list reference against its operation's list schema. The pending invoice `payment_type` returned null or an empty page before the fix. It now returns `data_not_ready` with either value of `match`. On `28d0bd030502`, the gate passed with `OLIST_SPEC` set and the full integration suite passed in 373.966 seconds under the shared lock.

## Follow-ups

- D0072 defines no public freshness field. A public data-age field needs a contract decision before implementation.

## Result

An MCP list can return detail-only fields and owned collections when the required detail has loaded and has no pending update. A known-ID read checks detail age and loads the record on demand. `invalid_arguments` gives the entity, the argument path and short lists of allowed values. The Agent MCP section of `README.md` shows a related-record request and how to locate an invalid argument. The coordinator checks the deployed pilot.
