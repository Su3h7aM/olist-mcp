# 0060: Resource descriptors and the typed query surface

- status: done
- agent: agent-2
- branch: issue/0060-query-surface
- depends-on: 0059, 0063, 0065
- touches: internal/query, tests
- docs: ARCH.md (replica, query layer, MCP, read path), .agents/DECISIONS.md (D0064, D0065, D0066)

## Goal

Define the typed query surface for orders, contacts, products, and owned order items. Compile authorized requests into one SQL statement and a demand plan. P0060-1 assigns typed ingestion and detail freshness to 0071, module grant migration to 0073, and the MCP runtime and cutover to 0074.

## Acceptance criteria

- [x] Descriptors identify fields, types, units, comparable keys, modules, and the catalog operations to load list and known-ID records. A table lookup supplies physical table identity.
- [x] Relations use the replica foreign keys. The descriptor derives the `replica.CheckRelations` input and refuses stored payload paths.
- [x] A pure compiler returns a statement with bound parameters, demand extents, and a plan with tables, fields, modules and predicates. It checks every selected account for module grants and applies fixed filters per account.
- [x] The compiler checks structural limits before it produces SQL. This includes depth, nodes, selector limits, total rows with lookahead, offset and `IN` values. It refuses an unknown field or enum, an ungranted relation, and grouping with included records.
- [x] SQL pages the root by `(account_id, olist_id)` before it adds children. Child collections keep parent-relative order. Aggregates use the filtered root rows. List SQL requires scan revisions from the runtime coverage check.
- [x] Unit tests check the model, permission proof, refusals, bound parameters, and SQL shape. A PostgreSQL probe checks the renamed replica schema and executes nested and grouped reads under the replica reader role.

## Notes

- Read `.agents/scratch/review-2026-11-29/R1-verdict.md` (R01–R13), `A4-deeporg.md` (the static-proof method and the refusal-not-null rule), `REVIEW.md`.
- Do not add a parser, a query language or a generic expression evaluator. The request type is ours and typed.
- A new stored relation is not one line: it needs a schema, a loader, a module mapping and a coverage decision. Do not promise otherwise in the descriptor documentation.
- If a case needs more than this slice, write it under Follow-ups; the coordinator decides.

## Log

- 2026-11-29: Added query descriptors for orders, contacts, products and owned order items. Field, relation and module names come from `internal/vocabulary`. Known-ID demand takes its integer path parameter from the catalog. The descriptor derives the three foreign-key checks from the relation graph. Unit tests verify the English graph and refuse payload paths. The table lookup is an input so 0069 can supply it. Startup wiring and database checks wait for 0063 and 0069. This change has no migrations or replica edits.
- 2026-11-29: P0060-1 proposes separate checks for typed ingestion and grant migration before the cutover. The current order detail loader does not fill `numero`, `situacao`, `origem`, `valor` or `data_criacao`. The list loader updates `synced_at` without refreshing the detail. A list timestamp cannot prove detail freshness. Current grants apply to operations, with fixed filters per operation and account. Check the renamed layout against the actual vocabulary. The old 0063 issue text gives `total_value` for an order, but the current review maps the list field to `amount` and the detail field to `order_total_amount`.
- XERJ sources verified in the workspace at `554f19ad`: `olistmcp-src internal/replica/relation_schema.go:21`, `internal/vocabulary/vocabulary_test.go:44`, `internal/replica/orders.go:30`, `internal/gateway/gateway.go:49`. Contract: `olist-api olist-api-v3/operations/get_pedidos-idPedido.md:1`, `olist-api-v3/operations/get_contatos-idContato.md:1`, `olist-api-v3/operations/get_produtos-idProduto.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Compiler design reference: `deeporg docs/DESIGN-COMPILER.md:25` (`5cf7a98010c592dd2b926cf5209cac0b447c1c3f`).

- 2026-11-29: Added the pure compiler. It admits each table and relation for every selected account, applies fixed predicates per account, binds typed values without float conversion, and returns SQL with an account predicate on each table and a demand plan. SQL takes the root page before it projects children. Grouped queries support count and exact numeric sum. A list statement requires verified scan revisions before it can execute. The request limit covers lookahead at every nested selector.
- 2026-11-29: Rebased onto 0063 at `b5e7dc59`. The descriptor keeps the physical `orders.total_value` and `products.name` mappings next to the corresponding vocabulary fields. The same table lookup supplies the SQL compiler and `CheckRelations` requirements. The PostgreSQL probe applied migrations 001–023 and passed `replica.CheckRelations` and SQL execution under `gateway_replica_reader`. It checked equal Olist IDs across two accounts, order item order, a child limit refusal, and exact grouped totals.

## Follow-ups

- 0069 supplies the physical table lookup from the sync registry. The startup relation check uses that lookup.
- 0071 covers typed ingestion, detail freshness and access paths. Verify order status and total after both known-ID and list ingestion, and measure representative name and status filters.
- 0073 migrates operation grants and fixed filters to module grants. The compiler takes the granted read modules and translated fixed predicates per account.
- 0074 adds the MCP tool, grant-filtered schema, coverage checks, bounded upstream loads, cursors and runtime limits. It removes the legacy read paths after parity passes.

- From 0064 (D0068): the invoice descriptor exposes a `document_url` field with the Gateway route `/v1/notas/{id}/comprovante`, never the bytes. When the policy stores module grants, remove the invoice-document special case in `internal/proxy/document.go` (`authorize`), which now borrows the `ObterNotaFiscalAction` grant.

## Result

`internal/query` defines the first four descriptors and compiles structured row and aggregate requests to parameterized SQL and a demand plan. The compiler accepts the replica table lookup as an input for 0069. It applies account and module restrictions before it emits SQL. A real replica probe confirms the three declared joins and executes the generated SQL under the read-only role.

P0060-1 establishes the prerequisites and cutover as follow-up issues 0071, 0073, and 0074.
