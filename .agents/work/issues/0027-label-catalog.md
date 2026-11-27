# 0027: Label catalog for Olist codes

- status: done
- agent: neon
- branch: issue/0027-labels
- depends-on: -
- touches: internal/labels/ (new), internal/catalog/cataloggen (if the generator is extended)
- docs: ARCH.md (MCP)

## Goal
The MCP returns labels, not codes (D0051). Build the catalog that maps each coded field to its label.

## Acceptance criteria
- [x] Generated from the OpenAPI: per schema and field, codes and labels from `x-enumDescriptions`, then from descriptions. Deterministic, committed, checked by the gate (like the catalog).
- [x] A reviewed override file for codes without a documented label; each entry names its source.
- [x] API: label lookup by resource, field and code; unknown code returns an explicit unknown with the code.
- [x] A report lists every enum without a label (the council counted 89 of 190).
- [x] Gate green.

## Log
- 2026-11-27: Inspected canonical OpenAPI spec (`5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Found 190 enum nodes total: 101 have `x-enumDescriptions` directly on the schema object, 69 have `x-enumDescriptions` on the parent OpenAPI parameter object, 16 document their codes in `description`, and 4 have no documented label in the spec.
- 2026-11-27: Shared OpenAPI loading and enum value formatting in `internal/catalog/cataloggen/openapi.go`, extended `cataloggen` with `-mode labels`, and verified `-mode catalog` output stays byte-for-byte identical to `internal/catalog/catalog_gen.go`.
- 2026-11-27: Added `internal/labels` package (`labels.go`, generated `labels_gen.go`, reviewed `overrides.json`, generated `unlabeled.md`, `labels_test.go`), `scripts/labels`, and wired `scripts/labels --check` into `scripts/gate` and `TESTING.md`.
- 2026-11-27: Also noted in `touches:` that `scripts/labels`, `scripts/gate`, and `TESTING.md` were updated as requested in the task brief.

## Follow-ups
- When official Olist sources are confirmed for the 4 remaining unlabeled enums (`notas/comprovante` `format`, `MeioRecebimentoBancoDetalheResponseModel.tipo`, `MeioRecebimentoGatewayDetalheResponseModel.tipo`, `CondicoesComerciaisOrcamentoRequestModel.tipo`) or for non-enum coded fields in response schemas (such as `ExpedicaoResponseModel.situacao` and `ServicosModelResponse.situacao`), add reviewed entries with sources to `internal/labels/overrides.json` and run `scripts/labels`.
- Update `ARCH.md` (coordinator-owned) if any package detail for `internal/labels` needs documentation.

## Result
- Extended `internal/catalog/cataloggen` with shared OpenAPI loading (`openapi.go`) and `-mode labels` (`labels.go`).
- Added `internal/labels`:
  - Generated deterministic `labels_gen.go` (matching `catalog.SpecSHA256` and `docs/olist-api.md`) with per-resource and per-schema label tables plus full OpenAPI enum audit records.
  - Added reviewed override file `internal/labels/overrides.json` (embedded via `go:embed`; empty until external sources exist; validated for required `source`, sorting, uniqueness, and no shadowing of documented OpenAPI labels).
  - Added lookup API: `Lookup(resource, field, code)`, `LookupInt(resource, field, code)`, `LookupSchema(schema, field, code)`, and `Catalog` methods. Unknown or unlabeled codes return `Result{Code: code, Label: "unknown (<code>)", Known: false, Source: SourceUnknown}`.
  - Added generated report `internal/labels/unlabeled.md` covering all 190 OpenAPI enum nodes (101 direct `x-enumDescriptions`, 69 parameter-level `x-enumDescriptions`, 16 `description`-parsed, 4 unlabeled).
- Added `scripts/labels` and wired `scripts/labels --check` into `scripts/gate` and `TESTING.md`.
