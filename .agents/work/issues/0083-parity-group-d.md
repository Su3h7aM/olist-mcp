# 0083: Replica parity group d: contacts completion

- status: done
- agent: agent-8
- branch: issue/0083-parity-group-d
- depends-on: -
- touches: internal/replica (registry_d file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group d of `docs/replica-parity.md` section 4: contact_people and the remaining typed columns of `contacts`.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set. The people keep `UNIQUE (contact_id, ordinal)`, the rule the README gives for a child record without its own identity (its ID is nullable); the reason is in the Log.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [x] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_d.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [x] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [ ] `docs/replica-parity.md` status column says `replicated` for each finished resource. The two people routes are `replicated`; `ObterContatoAction` stays `partial` for the contact types, which wait on P0083-1.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- `contacts` exists with list, detail and some typed fields (0071). Add the missing documented fields as `typedFields` data and the `contact_people` child table, filled from the contact detail.
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

### Plan

1. Migration `029_contact_people.sql` (the next free number after 028 of the module capability change): `replica.contact_people` and the typed columns of `replica.contacts` (trade name, state and city registration, rg, mobile and additional phone, invoice email, site, crm status, tax regime, marital status, sex, birth date, profession, nationality, parents, credit limit, notes, contact notes, created_at, address, billing_address, `seller_id`, `price_list_id`).
2. `internal/replica/registry_d.go`: one function that returns the group d entries (`contact_people`). Contacts entry edited in place, because this group owns it: typed fields, the two new relations, `StoreContactDetail`.
3. `StoreContactDetail` writes the contact through the generic reference upsert, then the people in the same transaction, and replaces them only when that observation won the parent row.
4. `contact_people` has no standalone route (its list and detail routes need the parent ID), so the registry records both child operations, and the sync fills the rows from the contact detail. Parity test and exclusions updated.
5. Tests: unit tests of the store, integration tests with the fake Olist (list sweep, detail, child from parent, two-sweep tombstone, two accounts with the same Olist ID).
6. `docs/replica-parity.md` status column and the partial-row row.

### Notes

- The issue and the brief point to a live key capture in "section 2.6" of `docs/replica-parity.md`. That section does not exist in the file on `dev` (the file ends at section 5). Group d needs it for nothing: the contact and contact-people responses are documented (`ObterContatoModelResponse`, `PessoaContatoModel`).
- Found a naming gap for `contacts.tipos[]`: the reviewed relation row (`relation contatos "tipos" contact_type contact_types`, `internal/vocabulary/overrides.tsv`) yields the single column `contacts.contact_type_id`, but the field is an array of contact types. A link table cannot be named under the current rule: a `table` row for a child of `contacts` sourced from `tipos` has the key `contatos/tipos`, which `table - "contatos/tipos" contact_types` already owns, and `internal/vocabulary/parity_test.go` fails on that collision ("source maps to tables"). Proposal P0083-1 asks the coordinator for the name. The rest of group d does not depend on it: contact types stay in `raw` until the decision.
- `contatos[]` (people) is nullable and may arrive without an ID (`PessoaContatoModel.id` is nullable). The table therefore keys a person by its parent key and position, `UNIQUE (contact_id, ordinal)`, which is the rule `internal/replica/README.md` gives for a child record without its own identity. Its `olist_id` column holds the documented ID when present.
- An enum that the contract types as an integer is stored as `bigint` (`tax_regime`, `marital_status`), as `orders.status` already is; a string enum is stored as `text`. The reviewed slug set lives in the query descriptor, so a column keeps the upstream code and the mapping stays in one place.
- `dataAtualizacao` is not a second column: the detail policy already stores it in `olist_updated_at`. The alias would duplicate one observation in two columns.

### Work

- `internal/storage/migrations/029_contact_people.sql`: `replica.contact_people` (parent key and position, nullable `olist_id`, the five documented fields, `raw`, `revision`) and the typed contact columns. `protect_table`, `protect_reference`, the `(account_id, <key>)` indexes and `CHECK` on the ordinal follow the conventions of `internal/replica/README.md`. The seller and the price list of a contact are foreign keys with their triggers and indexes.
- `internal/replica/registry_d.go`: `contactParitySpecs` returns the group d entry. The people have no standalone route (both routes need the parent ID), so `ResourceSpec.ChildOperations` records `ListarContatosContatoAction` and `ObterContatoContatoAction`, the parity test counts them, and the sync schedules no job for them.
- `internal/replica/contact_people.go`: `StoreContactDetail` stores the contact through the generic reference upsert (one upsert, no second copy of the observation guards), then the people in the same transaction. `contatos` is nullable: an absent or null field leaves the stored people as they are; the rows are replaced only when that observation won the parent row. The seller and price list rows are stored from the embedded objects, so the keys can point at them.
- `internal/replica/registry.go`: the contacts entry now carries the typed fields of `ContatoModel`/`ObterContatoModelResponse` as `typedFields` data and the detail store; `typed_fields.go` gains `projectInsert`/`payloadValue`, so a child insert reuses the field mapping instead of a second list of columns.
- `internal/vocabulary/overrides.tsv` with the regenerated `vocabulary_gen.go`: the two relation rows the naming pass missed, `contatos` `"vendedor"` -> `seller` -> `sellers` and `contatos` `"listaPreco"` -> `price_list` -> `price_lists`.
- `internal/sync/testdata/parity_exclusions.tsv`: the two operations of group d leave `pending`.
- Tests: `internal/replica/registry_d_test.go` (the people field, the registry data, list and detail projections), `tests/integration/contact_people_sync_test.go` (list sweep, detail, people from the parent, an older detail that cannot replace them, two-account isolation with the same Olist ID, the two-sweep tombstone), and `tests/mockolist/api.go` gives the demo contact its documented people.
- `docs/replica-parity.md`: the status column of the two people routes, the tables today of the contacts row, the two reference rows of section 2.2, the contacts edge and the tier remark.

### Evidence

- `olist-api-v3/schemas/ObterContatoModelResponse.md:46` and `:54`: the contact detail embeds `vendedor` and `listaPreco`.
- `olist-api-v3/schemas/PessoaContatoModel.md` with `BasePessoaContatoModel.md`: a person has `id` (nullable), `nome`, `telefone`, `ramal`, `email`, `setor`.
- `olist-api-v3/schemas/ContatoModel.md` and `BaseContatoModel.md`: the documented contact fields and their enumerations.
- `olist-api-v3/operations/get_contatos-idContato-pessoas.md`: the people list is a normal page with `limit` and `offset`.
- `internal/vocabulary/overrides.tsv` (`table contatos "pessoas" contact_people`, `relation contatos "pessoas" people contact_people`): the reviewed names.
- XERJ memory `3a85edb7` (table and relation rows are reviewed data; cite the row, not the line) and `d0165a01` (the contact update filter and the separate list and detail snapshots) shaped the store and the registry.

### Checks

- `mise run gate`: passed on the line rebased onto `dev` 5e7eb81a (the MCP cutover), twice: before and after that rebase.
- `mise run integration` (full set, `GATEWAY_TEST_DSN` on a local PostgreSQL 19 container): passed on the final line (`go test -tags integration ./tests/integration`, 184 s).
- Unit tests: `go test ./...` passed.

## Follow-ups

- P0083-1: the contact types stay in `raw`, so `ObterContatoAction` is `partial` in `docs/replica-parity.md` and the `tipos[]` relation row has no column. The other criteria of this issue are met.
- `internal/query/read_model.go` still exposes the seven contact fields it exposed before; the typed query surface does not list the new columns yet. That file is outside the `touches` of this issue.
- The formats of `dataCriacao` and `dataNascimento` are unverified: the contract gives `string` with no format. The columns are `timestamptz` and `date` with a direct cast, as the numeric columns already do. A live read of one contact (D0069, coordinator) confirms the shape before the pilot loads real data.
- The people of a tombstoned contact stay as rows, as the items of a deleted order do today: a reader reaches them only through a live parent. If the query surface needs them gone, a shared rule for children of a tombstone is the place to add it.

## Result

The contacts group is complete except the contact types. The replica stores the people of a contact and the documented contact fields, and the two people routes are registered, so the parity test counts them.

- Table: `replica.contact_people`, keyed by `UNIQUE (contact_id, ordinal)` because the documented person ID is nullable. Columns: `olist_id`, `name`, `phone`, `extension`, `email`, `sector`, `raw`, `revision`.
- Contacts: `trade_name`, `state_registration`, `city_registration`, `rg`, `mobile_phone`, `additional_phone`, `invoice_email`, `site`, `crm_status`, `tax_regime`, `marital_status`, `sex`, `birth_date`, `profession`, `nationality`, `father_name`, `mother_name`, `father_cpf`, `mother_cpf`, `credit_limit`, `notes`, `contact_notes`, `created_at`, `address`, `billing_address`, `seller_id`, `price_list_id`.
- To use them: query `replica.contact_people` with `contact_id`, or join `contacts` on `seller_id`/`price_list_id`. The sync fills both from `ObterContatoAction`; no job or setting is needed.

Gap: the contact types (`tipos[]`), on which `ObterContatoAction` stays `partial` (P0083-1).

