# 0075: One naming pass for every replica table, relation and field of the parity work

- status: done
- agent: agent-3
- branch: issue/0075-parity-names
- depends-on: -
- touches: internal/vocabulary (overrides.tsv, generated file, tests), internal/catalog/cataloggen (only if a new row kind is needed), docs/replica-parity.md (proposed names column)
- docs: docs/replica-parity.md

## Goal

P0070-1 and D0069: decide every name once, before the parity groups, so each data issue only uses names and ten agents do not edit one override file at the same time.

## Acceptance criteria

- [x] The vocabulary has a reviewed table name for each of the 41 resources of `docs/replica-parity.md` section 2 and each child table of section 4 (for example `order_installments`, `product_variants`, `invoice_items`, `stock_movement_logs`), relation names for the 20 edges, and field names for every field those tables expose. CRM tables are `crm_subjects`, `crm_actions`, `crm_annotations`, `crm_stages`. `ecommerce` becomes `ecommerce_channels`.
- [x] Convention (D0069): plural English `snake_case`; child `<parent singular>_<child plural>`; scan `<table>_scan`; foreign key `<target singular>_id`; one name for one concept across tables (the existing `revenue_expense_category_id`, `customer_id` on orders, `contact_id` elsewhere).
- [x] A test fails when a table, relation or field named in `docs/replica-parity.md` has no vocabulary row, and on a convention break.
- [x] `docs/replica-parity.md` "proposed table" column uses exactly these names.
- [x] `mise run gate` green.

## Notes

- Data only. No migration, no Go outside the vocabulary and its generator.

## Coordinator answer (2026-11-29)

Not blocked. Scope of this pass: every documented field, and the table and relation names of all 41 resources. For the 15 operations without a documented response schema, name only the table and its relations now; their field names come with the table issue, after the coordinator captures the key structure. List those 15 in the test as an explicit, named exclusion (reason `shape not documented, D0069`), so the coverage test stays strict for everything else.

## Log

- 2026-11-29: Read D0063–D0069 and the parity inventory. Section 5 identifies fifteen operations with no response schema, including receipts and product attachments. D0069 requires the coordinator to capture their key structure before table design. The acceptance criterion requires names for every exposed field, so that part cannot be completed from the pinned contract. The vocabulary currently derives field rows from contract schemas (`internal/catalog/cataloggen/vocabulary.go:125`). Await the coordinator’s captured structures and scope for those fields.
- 2026-11-29 (agent-3): Coordinator answer received; the pass is complete. Added the `table` kind to the vocabulary: one row names one table by its upstream source (a resource path, or a parent path and a field path when the contract has no route), with the parent table in the scope. A relation row gained a fifth column, the target table. Regenerated `vocabulary_gen.go` from the pinned contract: 64 table rows, 113 relation rows, and the two gateway field rows `origin_type` and `origin_id`.
- `TestParityNames` reads `docs/replica-parity.md` and fails when a table, relation or field the document names has no row; when a scan name is not `<table>_scan`; when a top-level table is not plural; when a child table does not start with the singular of its parent; when a relation name is not the singular of its target table or the child table's own name; when a child table has no relation from its parent; when one target is named by two concepts that are not declared role names; and when the † set of section 1 differs from `undocumentedShapes`, the fifteen named exclusions with the reason `shape not documented, D0069`. A deliberate rename of `orders` to `sales_orders` failed six checks, so the test is not vacuous.
- Naming decisions: `ecommerce` becomes `ecommerce_channels` (relation `ecommerce_channel`); `pagamento.categoria` becomes `revenue_expense_category` (the column is already `revenue_expense_category_id`, migration 023); three role relations keep the business role, because the existing column carries it: `customer`, `parent_product`, `responsible_user`; `stock_movement_logs` keeps its name outside `<parent singular>_<child>`, with the reason in the test. A reference the API cannot read stays a plain number with no relation: `fornecedores`, `contaContabil`, `idContaContabil`, `idForma`, `idOrigemVinc`, `idObjeto`; the polymorphic invoice `origem` is data (`origin_type`, `origin_id`).
- `docs/replica-parity.md` gained section 2.5 (convention, the three role names, the fifteen undocumented shapes), uses `ecommerce_channels` everywhere, lists `product_manufacturing`, and answers open questions 1, 4, 5, 6, 7, 8 and 9 from D0069 and this pass. The `overrides.tsv` line citations moved with the rows.
- Sources: section 2.2 of `docs/replica-parity.md` supplies every reference field and cites the pinned contract (SHA-256 `5a2bc545…`, `.refs/REFERENCES.md`). This pass read these schemas directly for the children the document does not enumerate, all at the same pin: `olist-api-v3/schemas/ListagemEstoqueItemResponseModel.md:46` and `DepositoModel.md:15` (the deposits of a stock item), `ObterFormaEnvioResponseModel.md:24` and `FormaFreteModel.md:15` (the freight methods of a shipping method), `LogMovimentacaoEstoqueResponseModel.md:16` (a movement's product and deposit), `ObterAgrupamentoResponseModel.md:24` and `ExpedicaoResponseModel.md:30` (the packages of a shipment), `TagProdutoModelResponse.md:23`, `ProdutoKitResponseModel.md:15` and `ProducaoProdutoResponseModel.md:15`. `xerj code olist-api` returns NONE-FOUND for these model names, so the split corpus files were read at the pin.

## Follow-ups

- From group A: `shipping_methods` names a relation `freight_method` to `freight_methods`, from `formasFrete[]` of the detail. It is a many-to-many link, so the issue decides between a link table and a fill edge.
- The fifteen undocumented shapes still need their key structure captured (D0069) before their table issues design columns.
- `product_variant_costs` (`/produtos/{idProduto}/variacoes/{idVariacao}/custos`) is named but has no documented reference field, so it has no relation row.

## Result

`internal/vocabulary/overrides.tsv` now reviews 64 table names (42 top-level, 22 child tables), 113 relation names with their target tables, and the two polymorphic column names. `vocabulary.TableOf` returns the table of an upstream source. `docs/replica-parity.md` uses exactly these names and states the convention in section 2.5.

A data issue takes its names from the vocabulary and adds no override row for a name this file or the document already fixes: `vocabulary.TableOf` for a table, `English(Relation, scope, field)` and `RelationTargets` for a relation, `English(Field, <schema scope>, field)` for a field.

Known gaps: the fifteen undocumented shapes need their key structure captured before their tables are designed; the `formasFrete` link of a shipping method is undecided (follow-up).
