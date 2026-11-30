# 0133: Cursor change counters

- status: in-progress
- agent: agent-3
- branch: issue/0133-cursor-change-counters
- depends-on: 0126, 0130, 0132 (merged)
- touches: internal/storage/migrations (058 and next, yours only), internal/replica (counter writes in the shared store paths only), internal/query (cursor binding only), query and MCP integration tests
- docs: docs/mcp.md

## Goal

P0123-1 "Sort, groups and paging" (cursor bullet) and D0083: a cursor must be invalidated by an accepted content change that can change membership or ordering between pages. Today the cursor binds the whole-list generation (0126) and the window generations (0132), but not row changes inside the same generation. Review of 0132 (`.agents/scratch/report-review/review-0132.md`) shows the case: page one of a date-filtered read returns IDs 10 and 20; a later list observation adds ID 5 to the same proved window (membership trigger, migration 055); the next page starts after 20 and the caller never sees ID 5, with no restart error. The same applies to grouped counts and ranks, and to whole-list reads (0126 follow-up).

## Acceptance criteria

- [ ] A transactional change counter per account and resource (conservative first, as P0123-1 says), advanced in the same transaction as a write that changes values, membership, a sort key, a group key or a metric input: row insert, value change, tombstone, window membership change, child collection replacement for collections used by reads. A repeated observation with the same values does not advance it.
- [ ] The cursor binds the counters of the root resource and of every resource the query reads (relation paths, collections), next to the proof generations. A changed counter gives the cursor error with the restart hint.
- [ ] Proofs, counters and results are read in the same snapshot.
- [ ] Tests: a positive observation between pages (the review scenario) for a window read and a whole-list read; a group read whose count changes between pages; an identical repeated observation does not invalidate. Gate and focused integration green.

## Log

- Installed change triggers on account-scoped replica tables and window membership. The triggers advance each affected account and table counter once per committed transaction. The native comparisons exclude observation time and revision updates. The whole-list trigger checks whether a revision changes membership under the published proof.
- XERJ `olistmcp-src` hits verified in the workspace (index commit `d8828aac2eb2`): `internal/query/window_extent.go:183`, `internal/storage/migrations/055_window_coverage.sql:31`, `internal/replica/read_schema.go:58`, `internal/replica/orders.go:246`, and `internal/replica/registry.go:466`.
