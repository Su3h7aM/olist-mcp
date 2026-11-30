# 0135: Read Olist percent numbers in the replica

- status: done
- agent: agent-1
- branch: issue/0135-olist-percent-numeric
- depends-on: -
- touches: internal/replica (typed field casts, olistNumeric and its rules test, purchase order storage only if needed), replica unit and focused integration tests, docs/status.md (one line)
- docs: docs/status.md

## Goal

The pilot log check (2026-11-30, `.agents/scratch/pilot-logs/report.md`, finding 1) found that `purchase_orders` never syncs on the pilot. Olist sends a typed numeric field as text with a trailing percent sign (shape `99%`). `olistNumeric` (`internal/replica/typed_fields.go`) accepts only a decimal comma, so PostgreSQL rejects the cast (`invalid input syntax for type numeric`, 52 times in 82 minutes). The page is one transaction, so the same page fails at every retry: 55 failed jobs, 0 completed, offsets stuck. Go-live is 2026-12-01, so this is urgent.

## Acceptance criteria

- [x] Find which purchase order field (list and/or detail path) carries the percent text. Check the `olist-api` contract (`xerj code olist-api`) and, read-only, the pilot logs. Record the field name in the log, never the value.
- [x] The shared `olistNumeric` cast (one place, no copy) accepts an optional trailing `%` together with the decimal comma forms: `10%`, `10,5%`, `1.234,56`, `0,00`, a plain JSON number, empty text. The stored value is the number without `%` (10 for `10%`, not 0.10). State this unit in the field description if the field is exposed in MCP.
- [x] Check every other typed numeric field that uses the same cast: the change must not alter any value that was valid before.
- [x] Unit test for the cast rules (the existing rules test) and a focused integration test: a purchase order page with a percent value stores the row and completes the job.
- [x] Do not change page atomicity in this issue. If you think one bad record must not block a page, write a proposal in `.agents/PROPOSALS.md` (and its index line) and name it in your report.
- [x] Gate and focused integration green on your line rebased onto `dev`.

## Notes

Small change. Do not over-engineer. The coordinator deploys and checks the pilot after merge.

## Log

- The saved pilot logs show 52 percent-shaped numeric errors on purchase order list inserts and 52 list failures with SQLSTATE `22P02`. The statement projects `desconto` and the numeric totals, but the failing parameter is absent from the log. A read-only query of stored purchase order list and detail payloads found no matching percent text. The pinned contract makes `desconto` the likely source. It is the only top-level numeric projection documented as text in the list response. The detail response also defines `desconto` as text. The detail path was not confirmed in the pilot logs.
- XERJ contract hits: `olist-api olist-api-v3/schemas/ListarOrdemCompraModelResponse.md:43` and `olist-api olist-api-v3/schemas/ObterOrdemCompraModelResponse.md:43` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- XERJ workspace pointers (indexed commit `04902c2a116d`): `olistmcp-src internal/replica/typed_fields.go:150`, `internal/replica/registry_n.go:37`, `tests/integration/purchase_order_sync_test.go:439`, `internal/replica/read_schema.go:21`, `internal/query/read_model.go:96`, and `internal/query/read_schema.go:328`. The existing registry rules test checks each typed numeric projection. The added MCP description goes through the existing registry-to-query metadata path in `internal/query`.

## Follow-ups

- After deployment, confirm that the pilot purchase order jobs advance and publish coverage. The saved logs do not confirm the specific JSON key or show a detail-stage failure.

## Result

The shared typed numeric cast removes one trailing percent sign from decimal-comma text or from a plain percentage. It keeps the percentage scale. The prior decimal-comma, JSON numeric and empty-text forms use the same conversions. The MCP `purchase_orders.discount` description states the percentage scale. The purchase order page keeps its transaction boundary.

The fictional purchase order test reproduced a stalled list job before the fix. After the fix, `TestPurchaseOrderSync` passed against a separate PostgreSQL container. The test checks completed coverage, the numeric discount and its MCP description. The replica and query race tests passed. `mise run gate` passed on dev base `0402646e`.
