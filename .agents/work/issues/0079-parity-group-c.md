# 0079: Replica parity group c: financial and account foundations

- status: done
- agent: agent-5
- branch: issue/0079-parity-group-c
- depends-on: -
- touches: internal/replica (registry_c file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group c of `docs/replica-parity.md` section 4: financial_accounts, bank_accounts, revenue_expense_categories, intermediaries, users, services, company_details, crm_stages, crm_subjects (deposits are done by 0069 and 0076).

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_c.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a reference from a parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- `revenue_expense_categories` and `intermediaries` exist as reference rows; extend them. `/contas-financeiras` stays pending in the parity file today because the old worker handled receivables and payables; register it now. `company_details` is a singleton per account.
- A response shape the contract does not document (`†` rows): decode the documented page or array shape, accept both, and log the open question; the coordinator captures the live shape (D0069). Never call the live API.

## Log

- Used the reference sweep and its revision checks. Source: `olistmcp-src internal/replica/reference_lists.go:30`, `internal/replica/registry.go:11`, `internal/replica/order_references.go:112`, and `internal/sync/detail.go:87` (`d22e244ffa08`).
- Checked the request parameters and response models in `olist-api olist-api-v3/operations/get_contas-financeiras.md:1`, `get_contas-bancarias.md:1`, `get_categorias-receita-despesa.md:1`, `get_intermediadores.md:1`, `get_intermediadores-idIntermediador.md:1`, `get_usuarios.md:1`, `get_servicos.md:1`, `get_servicos-idServico.md:1`, and `get_info.md:1` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- Checked the CRM list and detail shapes in `olist-api olist-api-v3/operations/get_crm-estagios.md:1`, `get_crm-estagios-idEstagio.md:1`, `get_crm-assuntos.md:1`, `get_crm-assuntos-idAssunto.md:37`, and `olist-api-v3/schemas/CrmAssuntoResponseModel.md:1`, `CrmAssuntoDetalheResponseModel.md:1`, and `CrmAssuntoResponseBaseModel.md:18` (same pin). The CRM subject links to the contact and stage of the same account.
- The `/info` response has no Olist ID. Its table reserves ID `1` inside each account. Enum columns use the reviewed vocabulary. The raw payload carries the original codes.

- Rebased on issue 0071. Used its English coverage keys and standard detail refresh. Moved the historical migration assertions before the current registry check, which now runs on the complete schema.

## Follow-ups

- The coordinator’s pilot capture on 2026-11-29 confirms that `/crm/estagios` returns an array with integer `id` and `ordem` and text `descricao`. Confirm whether the array respects `limit` and `offset` for a result with more than one page. The sync also accepts the standard page shape.
- Group O owns `crm_actions` and `crm_annotations`. The CRM subject detail keeps the recent item payloads and stores their limits and totals as typed columns. Group O can load the items into its own tables.

## Result

Migration `027_financial_account_foundations.sql` creates seven tables and extends expense categories and intermediaries. The registry schedules all nine resources and covers 13 GET operations. The fake Olist tests exercise list and detail ingestion, reference joins, same-account checks, and deletion after two complete sweeps.

`mise run gate` and `mise run integration` passed on `dev` base `63db0a703272`. The integration suite ran in 184.245 seconds. The gate used a clean database after the migration changed numbers.
