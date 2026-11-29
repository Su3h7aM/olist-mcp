# 0060: Resource descriptors, one evaluator and demand planning

- status: open
- agent: -
- branch: issue/0060-descriptor
- depends-on: 0059
- touches: internal/query, internal/replica, internal/vocabulary, internal/sync (demand entry point only), internal/storage/migrations (indexes), tests/integration, tests/mockolist
- docs: ARCH.md (replica, query layer, read path)

## Goal

Today a query is answered by two evaluators that already disagree (`internal/query/agent.go` against `internal/mcp/erp_read.go`: different size bounds, different arithmetic, different paging), and each of them is written per resource. D0064 replaces both with one model: a descriptor per entity, a compiler that produces one SQL statement plus a demand plan, and one evaluator — our SQL on the replica. The upstream never decides a row, a value or a total; it only loads data.

## Acceptance criteria

- [ ] One descriptor per entity: table, fields (name, type, unit), relations (name, target, cardinality, join expression), sort key, allowed predicates per field, coverage gate, and a demand expression (the documented operation and the parameter mapping used to load an extent).
- [ ] One pure function compiles a request into `(sql, demand[], plan)` where `plan` lists the tables, columns and predicates the statement touches. It touches no database.
- [ ] One evaluator: every answer is computed by that SQL. No code path computes a filter, a projection, a sum or a page from an upstream response.
- [ ] Demand plan: a fetch must be a superset of the demanded extent, bounded, and refused with an actionable error when the estimate exceeds one call. A partially loaded list is never treated as complete.
- [ ] Coverage gate: a statement that touches a table that is not verified for the demanded extent does not run; the caller gets an actionable error with a delay, not a shorter answer.
- [ ] Every field that can be filtered or aggregated has an index; an integration test reads `pg_indexes` and fails for a descriptor field without one.
- [ ] Differential test: the same request against a warm replica and against a cold one (demand path) returns the same rows and values after canonicalisation.
- [ ] A fixture adds a test-only entity with one descriptor entry and asserts that no file outside the descriptor changes.
- [ ] The HTTP API and the dashboard keep working; no visible behaviour change for them.

## Notes

- Read `.agents/scratch/review-2026-11-29/REVIEW.md` (findings 2, 3) and `A2.md` before you start.
- Do not add a query language, GraphQL, a parser or a generic expression evaluator. The request type is ours and typed.
- Keep policy out: the descriptor says what can be filtered; D0065 says who may filter it.
- The cost model is a decision (D0066): refuse before executing, never after.

## Log

## Follow-ups

## Result
