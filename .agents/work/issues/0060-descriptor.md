# 0060: One evaluator and one resource descriptor

- status: open
- agent: -
- branch: issue/0060-descriptor
- depends-on: 0059
- touches: internal/query, internal/replica, internal/sync (interfaces only), tests/integration, tests/mockolist
- docs: ARCH.md (replica, query layer)

## Goal

An agent question is answered from the replica, and the gap is filled from Olist. Today each of those two paths implements the same contract again: filters (`internal/query/agent.go:66`, `internal/mcp/erp_read.go:143`), paging (`agent.go:225`, `erp_read.go:143-172`), size limits (`agent.go:225` on the raw row, `erp_read.go:190` on the projected row), aggregates (`agent.go:155` in SQL `numeric`, `erp_read.go:225` with `big.Rat`). They already disagree. Adding the next 28 resources doubles that code.

This issue replaces both with a resource descriptor and one set of rules, so that "add a resource" becomes a data change, and so that the replica answer and the read-through answer are the same answer.

## Acceptance criteria

- [ ] Each resource is a descriptor: name (from 0059), list operation, detail operation, replica table, the field set with types and names, the sort key, and for each documented filter a predicate (column or declared unsupported). Filters with no declared predicate go to read-through; a filter is never dropped and never widened.
- [ ] One implementation of each rule: projection, ordering, paging, size bound, aggregate, and the "ready or read-through" decision. The size bound applies to the same representation on both paths.
- [ ] The read-through path builds its request from the same descriptor (official parameters via the vocabulary), so a new resource needs no new code on either path.
- [ ] A differential test asserts that the replica answer and the read-through answer are equal after canonicalisation, for a fixed query corpus per resource, with the replica filled and then emptied. It fails today; it must pass.
- [ ] A cost test bounds upstream calls for one page: at most `1 + ceil(n/100)` list calls, and zero per-row detail calls. No scan of the whole list to return the first page.
- [ ] Adding a resource is one descriptor entry: the test suite has a fixture that adds a test-only resource and asserts that no file outside the descriptor changes.
- [ ] Existing replica, sync and read-through tests pass; no behaviour change visible to the mirror or the MCP.

## Notes

- Read `.agents/scratch/review-2026-11-29/REVIEW.md` (findings 2 and 3) and `A2.md` before you start.
- Keep the policy layer out of this issue: the descriptor says what can be filtered, not who may filter.
- Do not add a query language, GraphQL or a generic expression parser. The filter set is the documented one, typed.

## Log

## Follow-ups

## Result
