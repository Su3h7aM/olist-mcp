# 0078: Replica parity group b: product catalogue

- status: done
- agent: agent-4
- branch: issue/0078-parity-group-b
- depends-on: -
- touches: internal/replica (registry_b file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group b of `docs/replica-parity.md` section 4: brands, product_categories (tree, no page), tag_groups, tags.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_b.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a reference from a parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- `products` references brands, categories and tags; add those foreign keys on `products` only as nullable columns filled from the product detail. Do not touch the product detail stage otherwise (group E owns it later).
- A response shape the contract does not document (`†` rows): decode the documented page or array shape, accept both, and log the open question; the coordinator captures the live shape (D0069). Never call the live API.

## Log

- 2026-11-29: Read D0063–D0067 and D0069. Mapped the existing `ResourceSpec`, full-scan, standalone-reference and product-detail paths. Baseline: `go test ./internal/replica ./internal/sync ./internal/vocabulary` passed.
- 2026-11-29: Verified the group B contract at pin SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api-v3/operations/get_marcas.md:53`, `get_categorias-todas.md:21`, `get_categorias-idCategoria.md:32`, `get_grupos-tags.md:53`, `get_tags.md:63`; schemas `ListagemMarcasResponseModel.md:12`, `MarcaResponseModel.md:12`, `ListarArvoreCategoriasModelResponse.md:12`, `ObterCategoriaResponseModel.md:12`, `CategoriaResponseModel.md:12`, `ListagemGruposTagsResponseModel.md:12`, `ListagemTagsResponseModel.md:12`, `TagProdutoModelResponse.md:12`; product references `ObterProdutoModelResponse.md:109`, `:112`, `:177`.
- 2026-11-29: The category tree is one documented object with recursive `filhas`, not a page or an undocumented shape. The tree decoder will flatten it for storage and keep the exact node bodies in `raw`.
- 2026-11-29: `products.tags[]` is many-to-many. Group B adds the direct nullable `brand_id` and `product_category_id` keys and stores embedded tag/group rows. Group E owns the `product_tags` join table.
- 2026-11-29: Added four registry entries, typed stores, the category-tree decoder, product reference projection and parity registrations. The migration started as 027 and became 028 after the parallel rebases. The generic sync now finishes an unpaginated response after one call even when one tree root expands to several rows.
- 2026-11-29: Rebased onto `dev` `63db0a70`. Adapted to English `Resource.Name`, `typedFields` and `detail_checked_at`. The next free migration number at this rebase was 027.
- 2026-11-29: Focused unit checks passed: `go test ./internal/replica ./internal/sync ./internal/vocabulary`. Focused integration checks passed: `TestProductCatalogueSync`, `TestIndexedRelations` and `TestReplicaIdentifiers` with `-race`.
- 2026-11-29: Rebased again onto `dev` `904c39e4` after group C. Migration 028 is the next free number. The existing `TestIndexedRelations` already applies all later migrations after its historical check, so no shared relation-test change remained.
- 2026-11-29: Rebased onto final `dev` `bb394239`. `mise run gate` passed. `mise run integration` passed in 222.489 s with the disposable PostgreSQL 19 container.

## Follow-ups

- Group E owns the `product_tags` join table.

## Result

Migration 028 adds `brands`, `product_categories`, `tag_groups` and `tags`, their scan tables and the D0067 relation indexes and triggers. The sync registry loads all four resources, flattens the category tree, loads category details and applies two-scan tombstones. Product detail fills nullable `products.brand_id` and `products.product_category_id` and stores embedded tags and tag groups.

The normal sync handlers schedule these resources for each active account. No client route or tool changes are required. `product_tags` remains group E work because the product-to-tag relation is many-to-many.

`mise run gate` and `mise run integration` pass on `dev` `bb394239`. No proposal was needed.
