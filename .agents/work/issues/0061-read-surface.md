# 0061: The MCP read surface is one typed query over the replica

- status: open
- agent: -
- branch: issue/0061-read-surface
- depends-on: 0059, 0060
- touches: internal/mcp, internal/query, internal/policy, tests
- docs: ARCH.md (MCP), .agents/DECISIONS.md (D0064, D0065, D0066)

## Goal

The MCP read surface is 11 hand-written tools over 3 of 31 entities, with filters copied from the Olist query parameters, two evaluators, raw Portuguese bodies on detail and a cursor per account. D0064 makes it a typed query over our model: joins, relations and long time ranges in one call, answered from the replica; D0065 cuts the schema by the grant; D0066 bounds it.

## Acceptance criteria

- [ ] One read tool whose input is a typed query: root entity, `where` with typed predicates, `include` with relations (each with its own `where` and `fields`, depth at most 5), `group_by`, `metrics`, `limit`, `cursor`. Nodes and depth are counted against the budget.
- [ ] The input schema is generated from the descriptors and cut by the credential's grant: an entity, field or relation outside the slice does not appear; a name outside the slice is a validation error, not an empty result.
- [ ] An unknown field, an out-of-enum value and a type mismatch are rejected by validation, before any SQL exists. Test per case.
- [ ] One result envelope: `shape` (`rows`, `record`, `aggregate`), `accounts[]` with rows, `cursor`, `total` where known, and a structured `error` with a stable `snake_case` code and an action. No table, replica, sync or upstream term (D0058, D0063).
- [ ] Limits per D0066 are enforced and tested per credential: depth, nodes, rows per selector, response bytes, `statement_timeout`. An over-budget query is refused with the limit it reached.
- [ ] Static proof tests, without a database: for a finance-only credential and a CRM-only credential, no ungranted table or column appears in the compiled SQL, the account predicate is present, and an ungranted relation is an error.
- [ ] The 20-question corpus exists as a fixture, including a 12-month aggregate and a 4-level question (customers -> orders -> items -> product -> cost history). It records: answers in one call, schema bytes loaded, wrong attempts before a valid call. The same corpus runs with one global tool and with one tool per domain; the choice is recorded with those numbers.
- [ ] The 11 read tools, the two relation tools and the second evaluator in `internal/mcp/erp_read.go` are deleted.
- [ ] A warm-replica read makes zero upstream calls; a cold read loads through the demand plan and returns the same answer.

## Notes

- Reads `.agents/scratch/review-2026-11-29/A4-deeporg.md` for the two properties to keep: static proof on the plan, and a refusal instead of an empty result.
- Do not add a tool that lists, searches or describes tools.

## Log

## Follow-ups

## Result
