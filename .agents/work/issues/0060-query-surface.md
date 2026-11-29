# 0060: Resource descriptors and the typed query surface

- status: in-progress
- agent: agent-2
- branch: issue/0060-query-surface
- depends-on: 0059, 0065
- touches: internal/query, internal/replica, internal/mcp, internal/policy, internal/vocabulary, internal/storage/migrations (access paths only), tests
- docs: ARCH.md (replica, query layer, MCP, read path), .agents/DECISIONS.md (D0064, D0065, D0066)

## Goal

Replace two hand-written evaluators (replica in `internal/query/agent.go`, read-through in `internal/mcp/erp_read.go`) and 11 hand-written tools with one compiler: descriptors per entity, one SQL statement over the replica, and one typed read tool whose schema is cut by the credential's module grant. The upstream only loads data. This issue merges the earlier 0060 and 0061: the compiler and the call that uses it are one deliverable, because the handoff between them is where the risk lives.

First slice: orders, contacts, products. Cost history (0062), the database rename (0063) and translated HTTP routes are separate.

## Acceptance criteria

- [ ] A descriptor per entity carries: table, fields (name, type, unit), relations (name, target, cardinality, join), the module of each field and relation, the access path each filter and join uses, comparable keys for range filters, and the demand expression (documented operation plus parameter mapping) used to load a known record.
- [ ] Every declared relation is backed by the four parts of D0067 and is compiled through the foreign key; a filter or a join through a stored payload path is refused by the descriptor at startup, not at query time.
- [ ] One pure function compiles a request to `(sql, demand[], plan)`: `plan` lists tables, columns, modules and predicates. It touches no database.
- [ ] The answer is always computed by that SQL. No code path computes a filter, projection, sum or page from an upstream response.
- [ ] Warm path: a read over covered data makes **zero** upstream calls; a test asserts the call count.
- [ ] Cold path: a list whose whole-resource coverage is missing or older than the sync interval refuses with `data_not_ready`, `retry_after` and a narrowing hint, and registers the demand. A known-ID read loads that record through the normal ingestion path, then executes in a new read snapshot. Never partial rows.
- [ ] Permissions by module (D0065): a query is admitted only when every table and relation belongs to a granted module, and a mutation-like capability is never implied by read. Static tests without a database: no table of an ungranted module in the SQL, account predicate present on every table, ungranted relation is an error, refusal returns a code.
- [ ] Limits (D0066): structural limits (depth, nodes, selected rows, offsets, `IN` values, lookahead) are checked before execution; `statement_timeout`, request deadline, upstream-call cap and encoded-byte cap hold at runtime. Tests per credential.
- [ ] Paging pages root records first by `(account_id, olist_id)`, orders each child by a parent-relative key, and binds the cursor to account, query and grant; a coverage-generation change invalidates the cursor.
- [ ] Deliberate refusals in this slice: `group_by` together with `include`; predicates on payload fields outside the declared typed fields; queries over a structural limit; queries whose completeness cannot be proved.
- [ ] One read tool is published with a grant-filtered schema. The 11 legacy tools stay until the new tool passes parity on orders, contacts and products, then are deleted in this issue's last commit together with `erp_read.go`.
- [ ] Tests: warm/cold equality per entity; refusal of an incomplete list; module refusal; two accounts with equal Olist IDs; fixed filters applied; page boundary after child fan-out; query executed under the PostgreSQL reader role.
- [ ] Representative `EXPLAIN` checks for the declared access paths (order by contact, order item by product, contact and product by name/status), recorded in the issue log. No per-field index assertion.

## Notes

- Read `.agents/scratch/review-2026-11-29/R1-verdict.md` (R01–R13), `A4-deeporg.md` (the static-proof method and the refusal-not-null rule), `REVIEW.md`.
- Do not add a parser, a query language or a generic expression evaluator. The request type is ours and typed.
- A new stored relation is not one line: it needs a schema, a loader, a module mapping and a coverage decision. Do not promise otherwise in the descriptor documentation.
- If a case needs more than this slice, write it under Follow-ups; the coordinator decides.

## Log

- 2026-11-29: Added query descriptors for orders, contacts, products and owned order items. Field, relation and module names come from `internal/vocabulary`. Known-ID demand takes its integer path parameter from the catalog. The descriptor derives the three foreign-key checks from the relation graph. Unit tests verify the English graph and refuse payload paths. The table lookup is an input so 0069 can supply it. Startup wiring and database checks wait for 0063 and 0069. This change has no migrations or replica edits.
- 2026-11-29: P0060-1 proposes separate checks for typed ingestion and grant migration before the cutover. The current order detail loader does not fill `numero`, `situacao`, `origem`, `valor` or `data_criacao`. The list loader updates `synced_at` without refreshing the detail. A list timestamp cannot prove detail freshness. Current grants apply to operations, with fixed filters per operation and account. Check the renamed layout against the actual vocabulary. The old 0063 issue text gives `total_value` for an order, but the current review maps the list field to `amount` and the detail field to `order_total_amount`.
- XERJ sources verified in the workspace at `554f19ad`: `olistmcp-src internal/replica/relation_schema.go:21`, `internal/vocabulary/vocabulary_test.go:44`, `internal/replica/orders.go:30`, `internal/gateway/gateway.go:49`. Contract: `olist-api olist-api-v3/operations/get_pedidos-idPedido.md:1`, `olist-api-v3/operations/get_contatos-idContato.md:1`, `olist-api-v3/operations/get_produtos-idProduto.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Compiler design reference: `deeporg docs/DESIGN-COMPILER.md:25` (`5cf7a98010c592dd2b926cf5209cac0b447c1c3f`).

## Follow-ups

- From 0064 (D0068): the invoice descriptor exposes a `document_url` field with the Gateway route `/v1/notas/{id}/comprovante`, never the bytes. When the policy stores module grants, remove the invoice-document special case in `internal/proxy/document.go` (`authorize`), which now borrows the `ObterNotaFiscalAction` grant.

## Result
