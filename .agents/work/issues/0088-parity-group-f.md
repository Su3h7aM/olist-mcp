# 0088: Replica parity group f: invoices

- status: done
- agent: agent-5
- branch: issue/0088-parity-group-f
- depends-on: 0077, 0078, 0079
- touches: internal/replica (registry_f file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group f of `docs/replica-parity.md` section 4: invoices, invoice_items, invoice markers (markers column).

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_f.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- `invoices` exists as a reference table filled from orders; extend it to a full resource with list and detail. Markers stay jsonb (D0069). Invoice document URLs stay out (D0068).
- Your migration number is 035 (assigned by the coordinator; do not take another).
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- The Olist contract uses nullable `idItem` for embedded items and `id` in item detail. The item route needs the invoice and item IDs. The sync saves one related read per lease so it can retry without reloading the parent.
- The naming pass missed two detail collections. Added `invoice_installments` and `invoice_integrated_payments` with invoice-scoped positions. Installment payment IDs arrive as strings and resolve to the same account's payment types and methods.
- XERJ contract sources, pin `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api olist-api-v3/operations/get_notas.md:1`, `olist-api olist-api-v3/operations/get_notas-idNota.md:1`, `olist-api olist-api-v3/operations/get_notas-idNota-itens-idItem.md:1`, and `olist-api olist-api-v3/operations/get_notas-idNota-marcadores.md:1`.
- XERJ schema sources, same pin: `olist-api olist-api-v3/schemas/ListagemNotaFiscalModelResponse.md:1`, `olist-api olist-api-v3/schemas/NotaFiscalItemModelResponse.md:1`, `olist-api olist-api-v3/schemas/ObterItemNotaFiscalModelResponse.md:1`, `olist-api olist-api-v3/schemas/ObterNotaFiscalModelResponse.md:185`, and `olist-api olist-api-v3/schemas/NotaFiscalPagamentoIntegradoModelResponse.md:1`. The detail schema points to `NotaFiscalParcelaModelResponse.md` for installments.
- XERJ code sources, confirmed on base `1730539ff9b5`: `olistmcp-src internal/replica/contact_product.go:74` for the reference detail path, `olistmcp-src internal/replica/list.go:74` for the marker revision, and `olistmcp-src internal/storage/migrations/006_replica_foundation.sql:97` for observation order. The marker route shape comes from the pilot capture in `docs/replica-parity.md` section 2.6.

## Follow-ups

- The pinned contract does not state a time zone for `dataInclusao`. Offset-bearing values use their offset. Local values use `America/Sao_Paulo`, which is the existing Olist observation convention. Live values were not checked.

## Result

Migration `035_invoices.sql` extends the existing invoice table and adds the scan, item, installment, and integrated payment tables. The `sync-invoices` job loads each active account on a full sweep. The parent detail fills all embedded children. Dedicated item details and markers use separate, resumable lease steps. Invoice origins remain two typed fields under D0069. Document routes remain on demand under D0068.


Checks passed on the `dev` base `8fa47eeb742c`: `mise run gate`, `mise run integration` (201.266 seconds), catalog and vocabulary parity, and all group F relation checks. The fake Olist test covers two accounts with the same IDs, a failed item request and its retry, and parent and child tombstones after two missed sweeps.
