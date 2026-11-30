# 0103: Replica parity: shipments

- status: done
- agent: agent-5
- branch: issue/0103-parity-shipments
- depends-on: -
- touches: internal/replica (registry_i file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (migration 043 only), internal/vocabulary (only rows the naming pass missed), internal/sync/testdata/parity_exclusions.tsv (only your rows), tests
- docs: docs/replica-parity.md (status column of your rows)

## Goal

D0069, developer priority (2026-11-30: replica 100% and MCP 100%): every record the Olist API exposes is in a typed replica table with its relations, and the MCP `read` tool serves it. This issue builds the shipments group: operations `ListarAgrupamentosAction`, `ObterAgrupamentoAction`; tables `shipments`, `shipment_packages`.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069). A child collection is owned only through its parent column (D0073).
- [x] Each resource is a registry entry (`replica.ResourceSpec`) in `internal/replica/registry_i.go`, one function that returns them, and one call line in `init` of `registry.go`. Field mappings are registry data (`typedFields`), not per-resource branches. Use the shared stages: list sweep (partitioned if the route needs a filter, 0094), detail, `StageChildren` / `readChildPage` for child lists (0087), the shared child collection store (0090).
- [x] The decoders accept keys that the contract does not document (0096 lesson); integer references equal to 0 mean unset (0097 lesson); numbers in text with a decimal comma go through the shared numeric cast (0097).
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): your operations move from `pending` to registered.
- [x] The MCP `read` tool lists the new entities and their relations (it derives them from the registry; check with a unit or integration test that one read with an include of the new child works).
- [x] Integration tests with the fake Olist: list sweep, detail, a child from its parent, a tombstone after two sweeps, two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished row.
- [x] `mise run gate` and focused integration tests are green; the coordinator runs the full suite at merge.

## Notes

- `/expedicao` groups orders and invoices for a carrier. References: `orders`, `invoices`, `carriers` / `shipping_methods` where the contract gives IDs.
- Your migration number is 043 (assigned by the coordinator; do not take another).
- Contract: `xerj code olist-api "<operationId>"` and the schemas it points to. Never call the live API. If the pilot replica holds no live sample of this resource, follow the contract and say so in the Result.
- Follow the newest groups on `dev` as the pattern: `registry_l.go` (service orders, partitioned list), `registry_e.go` and `child_collection.go` (product children), `registry_f.go` (invoices with items and markers).
- Six parity groups and three other issues run in parallel. Stay inside `touches:`. Expected shared-file conflicts: one line in `registry.go` `init`, rows in `parity_exclusions.tsv`, `docs/replica-parity.md`, vocabulary rows. Resolve them as the union of both sides when you rebase.

## Log

- 2026-11-30: Read D0063 to D0067, D0069, D0073, the replica conventions, and the service-order, invoice, and product-child patterns. Baseline `go test ./internal/replica ./internal/sync ./internal/vocabulary` passed.
- Contract evidence at the pinned Olist document: `olist-api-v3/operations/get_expedicao.md:1` and `get_expedicao-idAgrupamento.md:1`; `schemas/ListagemAgrupamentosModel.md:1`, `ObterAgrupamentoResponseModel.md:1`, `ExpedicaoResponseModel.md:1`, `ExpedicaoVendaResponseModel.md:1`, `ExpedicaoNotaResponseModel.md:1`, `VolumeExpedicaoResponseModel.md:1`, `LogisticaExpedicaoResponseModel.md:1`, `EmbalagemResponseModel.md:1`, `FormaEnvioResponseModel.md:1`, `FormaFreteResponseModel.md:1`, `TransportadorExpedicaoResponseModel.md:1`, and `ContatoModelResponse.md:1` (document SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- Mapping: `shipments` has identification, date, object count, and shipping-method relation. `shipment_packages` has the documented shipment scalars, order/invoice/contact/freight-method/carrier relations, packaging scalars, volume scalars, and logistics scalars. `idObjeto` and packaging `id` stay plain numbers. The contract gives no date format for the grouping and package `data` fields; they use `date`. `dataEmissao` uses the shared local-time timestamp transform.
- The detail embeds the complete `expedicoes` collection. The shared child store applies the parent fence and two-collection tombstone. No generic sync change was needed.
- Added migration `043_shipments.sql`, `registry_i.go`, registry unit tests, fake-Olist integration tests, and the MCP child-include test. The package table has all six documented foreign keys and the parent deletion trigger.
- Orders have a full resource schema and cannot use `StoreReference`. The package store keeps the embedded order identity, and the shared related stage loads `ObterPedidoAction`. A 403 or 404 keeps the embedded summary. This avoids a generic-reference schema change.
- Added the scoped vocabulary override `EmbalagemResponseModel/properties/tipo` code `2` to `box`. The global label `Caixa` maps to `cash`, which is wrong for packaging.
- XERJ project hits that shaped the implementation: `internal/replica/registry_l.go:51` (list/detail store), `internal/replica/registry_f.go:39` (reference data), `internal/replica/registry_e.go:49` and `internal/replica/child_collection.go:52` (embedded child store), `internal/replica/typed_fields.go:106` (shared numeric cast), `internal/sync/related.go:16` (related reads), and `internal/query/read_model.go:129` (derived relations).
- Verified: `go test -race ./internal/replica ./internal/sync ./internal/vocabulary`; `go vet ./internal/replica ./internal/sync ./internal/vocabulary`; `go vet -tags integration ./tests/integration`; `TestReplicaIdentifiers`; and `TestShipmentSync` plus `TestTypedMCPShipmentPackages` with `-race` all passed.
- Checklist coverage: parent and child references preserve an absent field and clear an explicit `null` or `0`; negative reference IDs fail validation; extra list-envelope keys keep the shared pagination and count checks; a `null` package collection keeps stored rows; `[]` is accepted; and an undocumented status word does not fail the page. The integration fixture checks all five child foreign keys for absent, `null`, and `0` references.
- Full `mise run gate` passed after the checklist hardening and the final rebase. Focused shipment tests passed with `-race`. A full `mise run integration` passed before the checklist hardening. The post-hardening full run started under the shared lock, but its result was lost when the calling tool timed out; the retry could not acquire the lock within 1700 seconds. The empty retry log is `.agents/scratch/0103/integration-final.log`.
- Review fixes: the shared child store now validates all child IDs before its first write and rejects duplicates. The shipment order stub uses `ON CONFLICT DO NOTHING`, so only a new stub starts pending. Bare numeric `0` is accepted as a clear; negative numbers and negative text IDs remain invalid.
- D0079 replaces the earlier null-collection rule. A null `expedicoes` value replaces no package rows and does not set the parent's `detail_pending`. The provisional shared collection-observation mechanism was removed. Issue 0105 owns the registry-driven per-collection observation; adopt it after 0105 lands.
- Added regressions for duplicate IDs without reconciliation, existing and new order pending state, bare-zero references, null-row preservation, empty-array tombstones, and compact MCP discovery through `describe`. Focused unit tests pass.
- 2026-11-30 (takeover agent): coordinator rebased the line onto dev picking (16f69767); resolved conflicts in `docs/replica-parity.md` (picking and shipments rows both replicated) and `tests/integration/replica_identifiers_test.go` (union of both word sets). 0117 and a scripts fix merged into dev during the wait; 0109 was still outside dev after 20 minutes of 2-minute polls, so no decoded adaptation was made. Rebased onto current dev clean. (0119) and, after 0109 landed as 8030a257, rebased onto 0109 and adapted the shipment writers to `internal/replica/decoded`: `shipmentRecord` checks identity only; the page store reads `formaEnvio` with `decoded.Optional`; detail, package, dependency and related paths use strict `olistReference`; child collections read `item.collection` with a `Present` guard; `StoreReference` and the order stub take `decoded.Reference`; the hand-written `shipmentReferenceID` is gone. Unit tests updated to the shared-decoder model.
- Final gate and focused integration on the adapted line: `mise run gate` passed; `go test -race ./internal/replica/...` passed; focused integration `^(TestShipmentSync|TestTypedMCPShipmentPackages|TestReplicaIdentifiers|TestPickingSync|TestMCPReadParity|TestCatalogParity|TestListReferencesReachTheRegisteredWriters)$` passed.
- Final focused integration command: `GOMAXPROCS=4 GATEWAY_TEST_DSN='postgres://postgres@127.0.0.1:50103/postgres?sslmode=disable' timeout 900 go test -tags integration -race -count=1 -p 1 -run '^(TestShipmentSync|TestTypedMCPShipmentPackages|TestProductChildrenSync|TestIndexedRelations|TestReplicaIdentifiers|TestMCPReadParity)$' ./tests/integration` passed in 38.740 seconds.
- Final `mise run gate` passed on `dev` at `b5dd18e9`. Per the coordinator rule of 2026-11-30, no agent runs the full integration suite; the coordinator runs it at merge.

## Result

The shipments replica is complete with migration 043, typed `shipments` and `shipment_packages` tables, six package foreign keys, registry-driven list/detail sync, child tombstones, and MCP discovery/include support. Review fixes reject duplicate child IDs before any write, preserve existing order pending state, accept bare numeric zero references, and use compact `tools/list` plus `describe` discovery. A null `expedicoes` value replaces no rows; D0079 collection observations are owned by issue 0105. The gate and focused integration regex pass. No pilot data was read.

## Follow-ups

- Adopt issue 0105's D0079 collection-observation mechanism after it lands.
