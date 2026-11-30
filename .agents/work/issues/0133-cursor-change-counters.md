# 0133: Cursor change counters

- status: done
- agent: agent-3
- branch: issue/0133-cursor-change-counters
- depends-on: 0126, 0130, 0132 (merged)
- touches: internal/storage/migrations (058 and next, yours only), internal/replica (counter writes in the shared store paths only), internal/query (cursor binding only), query and MCP integration tests
- docs: docs/mcp.md

## Goal

P0123-1 "Sort, groups and paging" (cursor bullet) and D0083: a cursor must be invalidated by an accepted content change that can change membership or ordering between pages. Today the cursor binds the whole-list generation (0126) and the window generations (0132), but not row changes inside the same generation. Review of 0132 (`.agents/scratch/report-review/review-0132.md`) shows the case: page one of a date-filtered read returns IDs 10 and 20; a later list observation adds ID 5 to the same proved window (membership trigger, migration 055); the next page starts after 20 and the caller never sees ID 5, with no restart error. The same applies to grouped counts and ranks, and to whole-list reads (0126 follow-up).

## Acceptance criteria

- [x] A transactional change counter per account and resource (conservative first, as P0123-1 says), advanced in the same transaction as a write that changes values, membership, a sort key, a group key or a metric input: row insert, value change, tombstone, window membership change, child collection replacement for collections used by reads. A repeated observation with the same values does not advance it.
- [x] The cursor binds the counters of the root resource and of every resource the query reads (relation paths, collections), next to the proof generations. A changed counter gives the cursor error with the restart hint.
- [x] Proofs, counters and results are read in the same snapshot.
- [x] Tests: a positive observation between pages (the review scenario) for a window read and a whole-list read; a group read whose count changes between pages; an identical repeated observation does not invalidate. Gate and focused integration green.

## Log

- Installed change triggers on account-scoped replica tables and window membership. The triggers advance each affected account and table counter once per committed transaction. The native comparisons exclude observation time and revision updates. The whole-list trigger checks whether a revision changes membership under the published proof.
- XERJ `olistmcp-src` hits verified in the workspace (index commit `d8828aac2eb2`): `internal/query/window_extent.go:183`, `internal/storage/migrations/055_window_coverage.sql:31`, `internal/replica/read_schema.go:58`, `internal/replica/orders.go:246`, and `internal/replica/registry.go:466`.
- Bound the extent table, root table, includes and dimension paths in the same repeatable-read transaction as coverage and results. XERJ `olistmcp-src` hits verified in the workspace (index commit `d8828aac2eb2`): `internal/query/extent.go:18`, `internal/query/extent.go:97`, `internal/query/extent.go:238`, `internal/query/execute.go:240`, and `internal/query/cursor.go:105`.

- The merge check found an outdated assertion in `TestTypedListStaysFreshAcrossSyncs`. The first page of the forced full sweep adds IDs 2 through 100, so the cursor must restart before publication. The separate no-op case also needed a fix: the cursor digest included the raw whole-list revision and freshness timestamp. The revision still proves membership, and a publication counts only if it changes that membership. Related resources use the same counters.
- XERJ `olistmcp-src` pointers for the follow-up, checked in this workspace: `internal/replica/scan.go:92`, `internal/sync/cycle.go:357`, and `internal/query/extent.go:52`.

- Resolved the rebase onto issue 0134 by walking both the order-item selector and its parent, including each selector’s relations. The parent window and collection checks stay in `proveOwnedRows`. XERJ pointed to `internal/query/dimensions.go:154`.

## Result

Migration 058 adds an account-scoped counter for each resource. The cursor binds those counters and the window proof used by the query. A whole-list sweep with the same values and membership keeps the cursor valid. A changed counter, an unavailable proof or a different window proof returns `invalid_cursor` with the restart hint. An identical observation can still invalidate a cursor if it adds a row to the proved membership.

`mise run gate` passed. Focused PostgreSQL integration tests passed with `-race` in 13.717 seconds. They cover a newly inserted row, admission of an existing row with the same values, a group count change, a related dimension change, child collection replacement, rollback and identical observations that keep membership.

Follow-up on `dev` at `04902c2a`: `mise run integration` passed both PostgreSQL test groups in 163.935 and 205.005 seconds. `mise run gate` passed. The new tests verify that an identical whole-list re-sweep keeps the cursor valid, even with new list positions, and that publication invalidates a cursor when it removes visible members without updating their rows.

After the rebase onto `dev` at `96b9f44b`, the order-item cursor test, the full `mise run integration` suite and `mise run gate` passed. The cursor test changes the item, order, product and parent contact separately while the same window proof stays active.
