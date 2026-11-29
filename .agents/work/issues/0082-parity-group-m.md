# 0082: Replica parity group m: cash and bank statements

- status: done
- agent: agent-5
- branch: issue/0082-parity-group-m
- depends-on: 0079
- touches: internal/replica (registry_m file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group m of `docs/replica-parity.md` section 4: cash_entries, bank_statements, bank_statement_movements.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_m.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- Depends on group C (financial_accounts, bank_accounts, revenue_expense_categories, on dev). A cash entry and a statement movement reference those tables with D0067 foreign keys.
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- The contract documents both list operations as paginated. The statement detail supplies movement IDs and the cash detail supplies attachments with nullable IDs. The naming pass omitted cash attachments. Added the reviewed name `cash_entry_attachments` and used parent position as identity. Markers stay in `markers jsonb` per D0069.
- Reused the reference list store, detail stage, and embedded reference store. The shared typed-field projection supports list-only counts because the statement detail omits them. The identifier test includes the new English terms.
- XERJ sources from the pinned Olist OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`.
  - `olist-api olist-api-v3/operations/get_caixa.md:127` and `olist-api olist-api-v3/operations/get_extratos-bancarios.md:97` define the paginated lists.
  - `olist-api olist-api-v3/schemas/ListagemLancamentosCaixaResponseModel.md:1`, `olist-api olist-api-v3/schemas/ObterLancamentoCaixaResponseModel.md:1`, and `olist-api olist-api-v3/schemas/AnexoResponseModel.md:1` define the cash fields and nullable attachment ID.
  - `olist-api olist-api-v3/schemas/ListagemExtratosBancariosResponseModel.md:1`, `olist-api olist-api-v3/schemas/ObterExtratoBancarioResponseModel.md:1`, and `olist-api olist-api-v3/schemas/MovimentacaoExtratoBancarioResponseModel.md:1` define the statement counts and movement fields.
- XERJ project sources at `904c39e4` include `olistmcp-src internal/replica/contact_product.go:74` for detail storage, `olistmcp-src internal/replica/list.go:59` for account write serialization, and `olistmcp-src internal/sync/parity_test.go:14` for registration coverage.

- Rebased on `bb394239` and changed the migration number to `029`. The first gate after the rebase used a database that had recorded the old filename. Its migration failed with SQLSTATE `42P07`. The gate passed on a fresh database.
- The fake Olist test also covers a cash list that starts before a statement creates an embedded cash identity. The list fills that row and queues its detail.

## Follow-ups

## Result


Migration `029_cash_and_bank_statements.sql` creates cash entries, bank statements, statement movements, and cash attachments. The sync worker schedules the two parent resources with their catalog list and detail operations. The parent detail stores its children in the same transaction.

`mise run gate` and `mise run integration` passed on `bb394239`. The integration test uses a fake Olist to verify typed fields, joins, same-account references, account isolation, and tombstones after two complete sweeps. No proposals or follow-ups. Live API behavior is unverified. The contract and fixtures were checked.
