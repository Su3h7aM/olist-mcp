# 0089: Replica parity group l: service orders

- status: done
- agent: agent-4
- branch: issue/0089-parity-group-l
- depends-on: 0077, 0079
- touches: internal/replica (registry_l file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group l of `docs/replica-parity.md` section 4: service_orders (and its markers column).

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_l.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- The `/ordem-servico` list documents a single record (contract gap, section 5): decode a page and accept both shapes; on the pilot the list answered 400 without parameters, so check which parameters the contract requires.
- Your migration number is 036 (assigned by the coordinator; do not take another).
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- 2026-11-29 (agent-4): Read D0063–D0067 and D0069. Confirmed one `service_orders` table, a standalone list and detail, and a `markers jsonb` column. The list contract documents one record while the live shape is a page, so the decoder will accept both. `idForma` stays a plain number because its target is unclear. `idContaContabil` stays a plain number under D0069.
- Contract evidence: `olist-api-v3/operations/get_ordem-servico.md:1`, `get_ordem-servico-idOrdemServico.md:1`, `get_ordem-servico-idOrdemServico-marcadores.md:1`; `olist-api-v3/schemas/ObterOrdemServicoModelResponse.md:1`, `ListagemOrdemServicoResponseModel.md:1`, `BaseMarcadorModel.md:11` (corpus pin: SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- Repository patterns: `internal/replica/registry_c.go:24`, `registry_m.go:43`, `financial_accounts.go:101`, `order_references.go:124`, `list.go:76`, `scan.go:14`; `tests/integration/cash_statement_sync_test.go:20`.
- Added migration 036, `registry_l.go`, unit tests and integration coverage. The table has all documented scalar fields, six foreign keys, a scan table and a `markers jsonb` column. The list decoder accepts the page and single-record shapes. The marker route uses the existing independent marker revision. `dataPrevista` uses the existing Olist convention: a local timestamp is interpreted in `America/Sao_Paulo` and stored in UTC.
- Added the `/ordem-servico` contract gap to `docs/olist-api.md`, as D0069 requires. This is the only documentation edit outside the issue's `docs:` list.
- Focused checks passed: `go test ./internal/replica ./internal/sync ./internal/vocabulary ./internal/query`; `go vet -tags integration ./tests/integration`; `GATEWAY_TEST_DSN=... go test -tags integration -race -count=1 -timeout 180s ./tests/integration -run '^(TestServiceOrderSync|TestReplicaIdentifiers)$'`.
- Full integration passed before rebase: `GATEWAY_TEST_DSN=... timeout 360s mise run integration` (`ok`, 240.930s).
- Rebased working change `vnnxwxlk` onto group F (`ysormtlp`), then onto the zero-date fix (`tzvvztyo`). Resolved the parity documentation and identifier-word conflicts by keeping both groups. Switched the detail store to the renamed shared helper `storeReferences` (`internal/replica/order_references.go:52`). Service-order `dataPrevista` now uses the shared timestamp transform, so zero dates and local timestamps follow the current replica convention.
- Full integration passed after rebase: `GATEWAY_TEST_DSN=... timeout 420s mise run integration` (`ok`, 208.359s).
- XERJ memory trap applied: migration 036 adds new identifier words, so `tests/integration/replica_identifiers_test.go` reviews them in the same change. The focused schema identifier test passed.
- Full gate passed after rebase: `GATEWAY_TEST_DSN=... CONTAINER_ENGINE=docker timeout 600s mise run gate`. The gate completed every step and reported `gate: passed`.
- Final zero-date base checks passed: focused unit tests and integration vet; focused database tests (`TestServiceOrderSync`, `TestReplicaIdentifiers`); full integration (`ok`, 225.210s); full gate (`gate: passed`, no leaks found).

## Follow-ups

- Confirm the live `ObterMarcadoresOrdemServicoAction` item shape when a service order is available. The contract defines an array of `BaseMarcadorModel`; the pilot account had no service-order ID.

## Result

Migration 036 adds `replica.service_orders` and `replica.service_orders_scan`. `registry_l.go` registers the list, detail and marker operations, maps every documented scalar field, and stores six protected same-account relations. `idForma` and `idContaContabil` remain plain numbers. The list decoder accepts both the documented single record and the live page shape. The marker route updates `markers jsonb` with its own revision.

Integration covers list and detail sync, embedded and standalone references, the marker child route, enum slugs, typed values, cross-account rejection, two accounts with the same Olist ID, and tombstones after two complete sweeps. `docs/replica-parity.md` marks all three operations and the resource as replicated. `docs/olist-api.md` records the list contract gap.

Checks: focused unit tests, integration vet, focused database tests, full integration and full gate all pass. No dependency or architecture proposal was needed.

