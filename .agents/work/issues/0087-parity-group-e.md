# 0087: Replica parity group e: products completion

- status: done
- agent: agent-3
- branch: issue/0087-parity-group-e
- depends-on: 0078
- touches: internal/replica (registry_e file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group e of `docs/replica-parity.md` section 4: product_variants, product_variant_costs, product_costs, product_tags, product_kit_items, product_manufacturing, product_attachments, product_change_logs.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each), including both products of a kit line and of a production line (D0073). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_e.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- Depends on group B (brands, product_categories, tags; on dev). Kit items and attachments: live shapes in section 2.6.
- Your migration number is 034 (assigned by the coordinator; do not take another).
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- Rebased onto every move of `dev`: the read model and CRM children, the sync
  failure causes (`observationFailure`, `errUpstreamStatus`,
  `telemetry.NewCause`), overlapping list partitions, and the ten-minute
  integration limit. Conflicts were in `internal/replica/list.go`,
  `internal/sync/children.go`, `internal/sync/detail_children.go`,
  `internal/sync/related.go`, `internal/replica/child_collection.go`,
  `internal/replica/registry.go`, the parity exclusions and the word list. Each
  resolution kept dev's version and re-applied this issue's change on top: the
  failure hooks, the `EmptyOnNoContent` handling and the `observation` fields of
  dev stay, and the path of a child or related route is built only in `read`.
- The group uses the shared child machinery of groups F, G and O:
  - the children with an account-unique Olist ID (`product_variants`,
    `product_variant_costs`, `product_costs`, `product_change_logs`,
    `product_attachments`) go through `Resource.storeChildPage`
    (`internal/replica/child_collection.go`): the two-collection tombstone,
    `missed_scans` and the parent-revision fence apply;
  - the three collections without an Olist identity (`product_tags`,
    `product_kit_items`, `product_manufacturing`) go through a new
    `Resource.replaceChildLinks` in the same file. It resolves the parent and
    retires the rows with the same `retireChildren`, keyed by
    (account, parent, ordinal). `storeChildPage`'s conflict target is
    `(account_id, olist_id)`, which a link row cannot satisfy; `invoice_items`
    keeps a separate store for the same reason;
  - the product detail writes the five embedded collections, and the cost history
    and change logs are child collections of the detail stage.
- Paging: one mechanism. `readChildPage` in `internal/sync/children.go` reads one
  page of a child route in path order; the parent-scoped `children()` stage reads
  one page per step through it, and `collection()` (`detail_children.go`) loops
  it to the last page and hands the store one complete page. `related.go` builds
  path values in path order and uses `collection`, so no second path builder
  exists. A route without page parameters answers one complete collection and is
  passed through as it comes.
- Read model (0091): the eight tables appear with no edit to a descriptor. A
  first attempt declared the component of a kit line and of a production line as
  a second relation to `products`; the model then created two owned collection
  edges with one name and refused the descriptor. P0087-1 was accepted (D0073):
  the derivation forms the parent's owned collection edge only for the relation
  whose column is the child's parent column (`ResourceSpec.ParentColumn`), and
  names the forward edges of a duplicated target from their columns
  (`parent_product`, `product`). The temporary plain-number component is gone:
  both foreign keys are back, with their indexes, same-account triggers and
  registry relations. `childParentColumn` was removed in favour of
  `spec.ParentColumn`, so the notion has one definition.
- Read-model checks: `TestMCPReadParity` and `TestMCPReadRelationIndexes` cover
  the eight tables, their fields and their relation indexes. No enum column is in
  this group, so no typed field carries `enum:`.
- Assumed shape: `ListarLogsAlteracaoProdutoAction` documents only
  `PaginatedResultModel` for its 200. The item schema
  `LogAlteracaoProdutoResponseModel` exists and nothing else uses it, so the route
  answers `{itens,paginacao}`; `DecodeChildPage` also accepts a bare array.
  Confirm on the pilot.
- XERJ and reference hits that shaped the code: `olist-api-v3/schemas/ObterProdutoModelResponse.md`,
  `VariacaoProdutoResponseModel.md`, `ListagemProdutoCustosResponseModel.md`,
  `ProdutoKitResponseModel.md`, `ProducaoProdutoResponseModel.md`,
  `AnexoResponseModel.md`, `TagProdutoModelResponse.md` and
  `LogAlteracaoProdutoResponseModel.md` (contract sha256 `5a2bc545…`), and
  `olist-api-v3/operations/get_produtos-idProduto-*.md`.

## Follow-ups

- The parent relation of a child comes first in `Relations`: `ParentColumn` reads
  that order, and `TestParityGroupERegistry` locks it for this group.
- `seo` and `produtos.fornecedores[]` stay in `raw`: no table or relation row
  names them, and a supplier is not readable.
- `product_manufacturing` repeats `producao.etapas` on every line of one product,
  because the table is the line list and the steps belong to the parent. A process
  with no component keeps one line with a null `product_id`.
- The cost and change-log collections are read once per product detail, and the
  variant costs once per variant, so a product with many variants costs one extra
  read per variant in each detail observation.
- Confirm the `logs-alteracao` envelope on the pilot (see Log).

## Result

- Eight new child tables in migration 034: `product_variants`,
  `product_variant_costs`, `product_costs`, `product_tags`, `product_kit_items`,
  `product_manufacturing`, `product_attachments`, `product_change_logs`, with
  typed columns for every documented field, `missed_scans`, a foreign key with its
  index and same-account trigger where the row names another table, and a
  tombstone trigger on the parent.
- `parityGroupE()` registers the eight resources on the shared child machinery:
  the product detail writes the five embedded collections, the cost history and
  the change logs are `Detail.Children`, and the variant costs are
  `Detail.Related` reads. The seven operations left `parity_exclusions.tsv`.
  A kit line and a production line keep both product relations (parent and
  component), and `TestMCPReadParity` reads a kit line to its component through
  the read model.
- One paged child reader (`readChildPage`) serves the parent-scoped `children()`
  stage and the detail stage alike.
- Everything is readable through the 0091 read model without an `internal/query`
  edit, and `TestMCPReadParity` exercises every table and field.
- Verified: `mise run gate` and `mise run integration` green, with
  `TestProductChildrenSync` covering the list, the detail, the children from the
  parent, the two routes the detail does not embed, the two-collection tombstone
  and two accounts that share the upstream IDs.

