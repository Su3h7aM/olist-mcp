# 0126: Typed sort, period groups, group paging and total

- status: in-progress
- agent: agent-1
- branch: issue/0126-sort-groups-total
- depends-on: 0122 (merged)
- touches: internal/query (planner, compiler, cursor, schema, execution), internal/mcp (read wiring only), query and MCP tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

Work item C of P0123-1, accepted as D0083 (read P0123-1 "Sort, groups and paging" and "Optional total and discovery" in `.agents/PROPOSALS.md`, and D0082/D0083 in `.agents/DECISIONS.md`). D0083 removes `group_scope: "combined"`: groups over several accounts stay per account. Do not do window coverage, dimensions through relations or `order_items` (other issues).

## Acceptance criteria

- [ ] Root `order_by: [{"field": "<typed date>", "direction": "asc|desc"}]`, `NULLS LAST`, then `(account_id, olist_id)`. One ordering and keyset comparison shared by the row page and the root-page CTE. Rejected for known-ID reads and with offset plus cursor.
- [ ] `group_by` accepts `{"field": "<date>", "period": "day|week|month"}` beside plain field names. Instants convert to `America/Sao_Paulo` before truncation; ISO weeks start Monday; the bucket is `YYYY-MM-DD` under the field name.
- [ ] Group pages: default 10, maximum 75, a cursor for the next group page, lookahead charged to the row budget. Groups ordered by their typed tuple with explicit nulls. Optional leading metric sort `{"metric": "sum|count", "field": "...", "direction": "desc"}` with the group key as tie-breaker.
- [ ] Versioned encrypted cursor with the typed boundary, null rank and tie key (rows) or group tuple and metric (groups), bound to query, accounts, order and grant, within the 2048-character limit. Invalid version or a changed query gives the cursor error with a restart hint. Window-proof digests come later (issue for item D); leave a clear extension point, no speculative code.
- [ ] `total: true` returns a top-level integer `total` (rows, or groups for an aggregate) from the same statement and snapshot; omitted by default with no count work.
- [ ] Which fields are sortable and groupable by period comes from the descriptor (typed date columns with the index from 0124). Until 0124 merges, test with existing typed date fixtures (for example `invoices.issue_date`, `receivables.due_date`).
- [ ] `describe` states sort fields, periods and page caps. `docs/mcp.md` updated. Tests: tied and null dates, offset and cursor, 26 or more groups, metric rank ties, empty totals, no count when `total` is absent. Gate and focused integration tests green.

## Log

- The issue workspace starts at `cba65a3a`. The typed and indexed business fields from 0124 are in its ancestry (`80d161a5`).
- XERJ located the existing cursor, executor, and discovery paths (`olistmcp-src internal/query/cursor.go:1`, `internal/query/execute.go:173`, `internal/query/read_schema.go:132`, indexed at `e3cb83cacb7c`). The code in this workspace is the implementation baseline.
- Row sorting uses the descriptor's indexed date fields. The PostgreSQL test passes for both directions, tied dates, nulls last, an offset followed by a cursor, and a changed sort. Unit tests check cursor version and scope.
- XERJ located the integration seed helper (`olistmcp-src tests/integration/mcp_test.go:126`, indexed at `e3cb83cacb7c`).
