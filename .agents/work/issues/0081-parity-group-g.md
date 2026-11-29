# 0081: Replica parity group g: receivable and payable receipts

- status: done
- agent: agent-7
- branch: issue/0081-parity-group-g
- depends-on: -
- touches: internal/replica (registry_g file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group g of `docs/replica-parity.md` section 4: receivable_receipts, payable_receipts.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_g.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- The parents (receivables, payables) exist. A receipt is a child of its account: fill it from `/contas-receber/{id}/recebimentos` and `/contas-pagar/{id}/recebimentos` as a detail dependency of the parent, refreshed when the parent detail is refreshed (0071 rules).
- Response shape: the pinned contract documents an unpaginated array of `ObterRecebimentosModel`; see `docs/replica-parity.md` section 2.6. Never call the live API.
- Follow the current registry and generic array-decoder patterns. Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- 2026-11-29: Read D0063–D0067, D0069, issue 0071, the registry, financial-account ingestion, detail refresh, relation checks, and parity tests. Final base is `dev` at `5e7eb81a`. Group C is present. This issue uses migration 029 after migrations 027 and 028.
- XERJ `olistmcp-src`: `internal/replica/registry.go:11`, `internal/replica/registry_c.go:24`, `internal/replica/foundations.go:15`, `internal/replica/financial_accounts.go:87`, `internal/sync/detail.go:23`, `internal/sync/detail_refresh.go:10`, `internal/replica/relation_schema.go:22`, and `internal/sync/parity_test.go:13`. The existing dependency hook loads standalone reference details only. A generic child-collection hook was needed for receipt arrays.
- XERJ `olist-api`, pinned SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api-v3/operations/get_contas-pagar-idContaPagar-recebimentos.md:37`, `olist-api-v3/operations/get_contas-receber-idContaReceber-recebimentos.md:37`, and `olist-api-v3/schemas/ObterRecebimentosModel.md:1`. Both operations document an unpaginated array. The coordinator's pilot capture in `docs/replica-parity.md` section 2.6 confirms the keys and JSON types.
- Added `receivable_receipts` and `payable_receipts` with typed fields and parent foreign keys. The parent detail policy names its child collection. The sync fetches the child array, stores present rows, and tombstones a missing row after two complete collections. A parent-revision fence discards a child observation that started before a newer parent write. `tipo` has no documented enum values, so the replica keeps its code as text.
- Added unit tests for the array decoder, parent identity, and registry shape. Added integration tests for both parents, both accounts, typed values, parent detail refresh, `CheckRelations`, cross-account rejection, and the two-collection tombstone rule. Targeted unit tests, vet, and the two integration tests pass.
- Final validation on `5e7eb81a`: `mise run gate` passed. `mise run integration` passed in 150.112 s with the disposable PostgreSQL 19 container. The first full integration run exposed missing receipt routes in older financial fixtures; those fixtures now serve the child arrays.

## Follow-ups

- None.

## Result

`receivable_receipts` and `payable_receipts` are typed replica tables with parent foreign keys, same-account triggers, relation indexes, raw payloads, revisions, and two-collection tombstones. `registry_g.go` registers both resources. Receivable and payable detail policies fetch their receipt arrays through the generic child-collection hook. Direct receipt-route reads use the same registry store.

Use the normal receivable or payable sync to load receipts. A missing receipt is tombstoned after two complete parent-detail child collections without it. `tipo` stays as a text code because the contract documents no enum values. No group G gaps remain.

