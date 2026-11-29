# 0077: Replica parity group a: catalogue lookups

- status: done
- agent: -
- branch: issue/0077-parity-group-a
- depends-on: -
- touches: internal/replica (registry_a file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group a of `docs/replica-parity.md` section 4: contact_types, payment_types, receiving_methods, payment_methods, shipping_methods, freight_methods, carriers, transaction_types, ecommerce_channels (rename the `ecommerce` table).

## Acceptance criteria

- [ ] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [ ] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [ ] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_a.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [ ] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [ ] Integration tests with the fake Olist: list sweep, detail where it exists, a reference from a parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [ ] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [ ] `mise run gate` and `mise run integration` green.

## Notes

- These tables exist as reference rows today (name + raw). Add the typed columns and the standalone sync where a route exists; keep the order and financial dependency paths working. Decide the shipping_methods to freight_methods link (`formasFrete[]`) as a child link table or a nullable key, and log why.
- A response shape the contract does not document (`†` rows): decode the documented page or array shape, accept both, and log the open question; the coordinator captures the live shape (D0069). Never call the live API.

## Log

### Decisions

- Float key: the freight link is `freight_methods.shipping_method_id`, a real column with its index and same-account trigger. `formasFrete[]` is an array, so one key on `shipping_methods` cannot hold it; a link table would need table and relation rows that the 0075 naming review does not have; and a freight method belongs to the shipping method that lists it. A freight method that leaves the list keeps its row and loses the link, because orders, invoices and quotes name it too.
- The shipping method detail runs the list's detail stage (`detail`, `detail_checked_at`, `detail_pending`, the contacts page store and `standardDetailRefresh`), so a changed list item asks for a new detail and a detail outside the list is rechecked on the rolling sweep.
- Typed columns are real columns written from the payload through the 0071 `typedFields` mechanism, not virtual columns: the mechanism landed in `dev` (0071) while this issue was open, and it is the project's one way to project a field.
- `StoreReference` now projects `typedFields` for every reference resource, not only for one with a detail store: four group A resources have no route of their own, so a parent response is the only observation they get.
- Every group A resource declares `name` among its typed fields, because a payload of these lookups carries `nome`. The page store has its own name expression, so its projection leaves a typed `name` out; a resource without typed fields keeps the generic name path.
- `StoreReference` projects `typedFields` whether or not the resource has a detail store: `columns` starts with the generic name and a resource that declares typed fields replaces that projection with its own.
- A list page keeps a typed value its payload does not carry, and does not replace a newer observation. PostgreSQL has no `FROM` in `ON CONFLICT DO UPDATE`, so the page reads the value it selected (`selectedAssignments`).
- The five list resources are full sweeps: none of their list operations takes an update filter (section 2.3). `payment_methods` is unpaginated: the contract documents `itens` with no `paginacao`, so it has its own decoder and `Unpaginated`.
- `payment_types` and `receiving_methods` keep their detail operation as a dependency load only: the detail model documents the same fields as the list model.

### Done

- `029_catalogue_lookups.sql`: renamed `ecommerce` to `ecommerce_channels` and recreated the `orders` trigger that names it; typed columns and grants; backfill from `raw`; `freight_methods.shipping_method_id` with index, trigger and `protect_reference`; `shipping_methods` detail columns; `contact_types`; list columns and `*_scan` tables for the five lists.
- `internal/replica/registry_a.go`: the nine entries, `decodeReferenceItems`, `StoreDetailWithFreight`; the group's resource variables moved out of `registry.go`, and one `append` line in `init`.
- `internal/replica/order_references.go`, `reference_lists.go`, `typed_fields.go`: the projection rules above.
- Parity test: the five list operations moved from `pending` to registered; unit tests for the decoder and the registration.
- New words of `replicaWords` (channels, channel, sales, payer, gateway, logistics, details, description, external, delivery, profile).
- `indexed_relations_test.go` compares the registry with the foreign keys of its 023 snapshot only, so a relation of a later migration is not reported missing by three parallel groups.
- Tests: `TestCatalogueLookupSync` (five lists, two accounts with the same Olist ID, the shipping method detail with its freight list, a changed list item, an embedded summary that cannot replace a detail, the two-sweep tombstone) and `TestCatalogueLookupSchema` (typed columns and `CheckRelations`).

### Traps

- A same-account trigger stores the referenced table name as a text argument, so renaming `ecommerce` broke `orders.ecommerce_id` until the migration recreated the trigger (replica README rule).
- `INSERT ... ON CONFLICT ... DO UPDATE` in PostgreSQL has no `FROM` clause, so a typed assignment in a list page cannot read the payload again.

### XERJ

- `olist-api-v3/schemas/MeioRecebimentoResponseModel.md:51` (formas is a code array; contract sha256 5a2bc545) and `:1` (required fields), `olist-api-v3/operations/get_meios-recebimento.md:156` (no `paginacao`).
- `olist-api-v3/schemas/FormaEnvioModel.md:1`, `ObterFormaEnvioResponseModel.md:1` (`formasFrete[]`), `FormaFreteModel.md:1`, `FormaEnvioResponseModel.md:1` and `FormaFreteResponseModel.md:1` (an embedded freight method carries id and nome only).
- `olist-api-v3/schemas/FormaPagamentoModel.md:1`, `FormaRecebimentoModel.md:1`, `TipoContatoModel.md:1`, `ListarTiposDeContatosModelResponse.md:1`, `TransportadorResponseModel.md:1`, `NaturezaOperacaoResponseModel.md:1`, `EcommerceResponseModel.md:1`, `MeioRecebimentoBancoDetalheResponseModel.md:1`, `MeioRecebimentoGatewayDetalheResponseModel.md:1` (typed fields).
- Project memory: use the field `listPath`/`detailPath` of a typed field, not `Operation.List`, when a list has no pagination (issue 0069 pitfall).

## Follow-ups

- `payment_methods.formas` is a list of receiving method codes (section 5, item 11 of `docs/replica-parity.md`). It stays in `raw` until the coordinator decides whether it is a reference with a link table and naming rows.
- A 404 on a shipping method detail keeps its freight links until the list tombstones the row: the generic detail path has no hook for the freight list.
- The query surface (`internal/query`) does not describe these tables yet; the relation of `freight_methods` is in the registry for whichever issue adds them.

## Result

Parity group A is replicated: nine resources with typed columns, five scheduled lists, the shipping method detail that fills the freight list, and no reference row without its fields.

- **Tables** (`029_catalogue_lookups.sql`): `contact_types` (new), `payment_types`, `receiving_methods`, `payment_methods`, `shipping_methods`, `freight_methods`, `carriers`, `transaction_types` and `ecommerce_channels` (renamed from `ecommerce`). Every documented scalar is a typed column (text for an enum code, `bigint` for an identifier); the existing rows were backfilled from `raw`.
- **Sync**: the five list operations are registered with `ListarTiposDeContatosAction`, `ListarFormasPagamentoAction`, `ListarFormasRecebimentoAction`, `ListarMeiosRecebimentoAction` and `ListarFormasEnvioAction`; each has a `*_scan` table, so a record is tombstoned only after two complete sweeps. `payment_methods` decodes an unpaginated `itens` response. The shipping method detail stores `formasFrete[]` in `freight_methods`, with the link on the freight row.
- **Relations**: `freight_methods.shipping_method_id` has the four parts of D0067 (key, `(account_id, shipping_method_id)` index, same-account trigger, typed target). `replica.CheckRelations` passes in `TestCatalogueLookupSchema`.
- **Refresh**: a list observation rewrites `raw` and its typed fields; a parent observation of an embedded-only resource rewrites `raw` in revision order; `detail_loaded` from a standalone detail stops an embedded summary from replacing it.
- **Tests**: `TestCatalogueLookupSync`, `TestCatalogueLookupSchema`, unit tests for the decoder and the registry, plus the parity test that now counts the five operations as registered.
- **Gate**: `mise run gate` and `mise run integration` green on the line rebased onto `dev`.
