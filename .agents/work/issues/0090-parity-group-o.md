# 0090: Replica parity group o: CRM detail

- status: done
- agent: agent-8
- branch: issue/0090-parity-group-o
- depends-on: 0079
- touches: internal/replica (registry_o file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (one migration), internal/vocabulary (only rows the naming pass missed), tests
- docs: docs/replica-parity.md (status column)

## Goal

D0069, developer priority: every record the Olist API exposes is in a typed replica table with its relations. This issue builds group o of `docs/replica-parity.md` section 4: crm_actions, crm_annotations, and the crm_subjects markers column.

## Acceptance criteria

- [ ] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`, naming pass 0075), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [ ] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069).
- [ ] Each resource is a registry entry (`replica.ResourceSpec`). Put the new entries in `internal/replica/registry_o.go` as one function that returns them, and add one call line in `init` of `registry.go`; edit an existing entry in place only when this group owns that resource. Field mappings are registry data (`typedFields`), not per-resource branches. A resource with its own list route has a standalone sync; one without a route is filled from the parent responses that embed it.
- [ ] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): the operations of this group move from `pending` to registered.
- [ ] Integration tests with the fake Olist: list sweep, detail where it exists, a child from its parent, a tombstone after two sweeps, and two accounts with the same Olist ID.
- [ ] `docs/replica-parity.md` status column says `replicated` for each finished resource.
- [ ] `mise run gate` and `mise run integration` green.

## Notes

- Depends on group C (crm_subjects, users, on dev). Group C keeps recent actions and annotations inside the subject detail payload: replace that with these child tables. CRM subject markers: live shape in section 2.6 (empty on the pilot).
- Your migration number is 038 (assigned by the coordinator; do not take another).
- Undocumented response shapes: the live key structure is in `docs/replica-parity.md` section 2.6 (captured 2026-11-29). Never call the live API.
- Follow the patterns of groups A to C on `dev` (`registry_c.go`, `foundations.go`, the generic array page decoder). Do not add a `resource == X` branch to shared code; extend the registry data instead.

## Log

- 2026-11-30: read `AGENTS.md`, `PLAN.md`, `ARCH.md`, `TESTING.md`, D0063 to D0069, the parity document (sections 1, 2.1, 2.2, 2.6, 3, 4, 5), `internal/replica/README.md`, the registry of groups A to C, G and M, and the receipts sync test.
- Contract read from the pinned reference: `operations/get_crm-assuntos-idAssunto-acoes.md`, `get_crm-assuntos-idAssunto-acoes-idAcao.md`, `get_crm-assuntos-idAssunto-anotacoes.md`, `get_crm-assuntos-idAssunto-marcadores.md`, and the schemas `ListagemCrmAssuntoAcoesResponseModel`, `ObterActionModelResponse`, `CrmUsuarioResumoModel`, `CrmAnotacaoResponseModel`, `MarcadorAssuntoResponseModel` (`.refs/olist-api-v3/`).
- Plan: two child resources of `crm_subjects`. The list routes name the parent in their path (`/crm/assuntos/{idAssunto}/acoes`), so the sync needs a parent-scoped list stage: the parent-scoped page store `StoreParentPage`, one page per step, and a collection revision per parent. The action detail route carries `idContato`, which the list model does not, so `crm_actions` has a detail stage of its own on the same job. Markers go to a new `crm_subjects.markers` column.
- Traps found: `TestReplicaIdentifiers` needs the new words `completed`, `responsible` and `user`; the vocabulary inventory has no relation row for the `usuario` of a CRM annotation, so that reference stays data (follow-up).
- 2026-11-30: implemented. Migration 038 adds `crm_actions` (with its detail columns and a detail queue) and `crm_annotations`, the `*_scan` tables of both, the parent triggers on `crm_subjects`, and the `markers`/`markers_revision` columns of `crm_subjects`.
- The sync grew one generic stage: `StageChildren` in `internal/sync/children.go`, driven by the registry field `StoreParentPage`. It walks the parents of `spec.Parent` in Olist ID order, one page per step, one observation revision per parent's collection, and `replica.ReadySweep` marks the account-wide sweep ready at the end. `read` now fills the path parameters in the order that the path names them: the catalog lists them in another order (`ObterCrmAssuntoAcaoAction` lists `idAcao` first), and the first implementation built `/crm/assuntos/101/acoes/42`.
- The detail stage gained the parent's Olist ID for a child route (`cycle.parentID`). A child row needs it because the route names both identities.
- The shared child collection store (`internal/replica/child_collection.go`) now serves the receipts too, so the parent lookup, the fence and the two-collection tombstone exist once. The marker item is validated against the documented keys of its route: orders and financial accounts allow `descricao`, a CRM subject allows `descricao` and `cor`.
- Interval of both CRM resources is one hour, not 15 minutes: a cycle costs one request per subject per resource, and the routes only accept creation-date filters, so every cycle is a full sweep.
- `crm_subject_id` is nullable, unlike a bill's receipt parent: the dashboard demo seeder writes records for every synced resource without a parent, and a nullable reference is the existing convention for every other replica key. The sync always fills it.
- Rebasing onto the moved `dev` (group F and the zero-date fix) conflicted in `internal/sync/checkpoint.go`, `internal/sync/cycle.go` and `tests/integration/replica_identifiers_test.go`. Resolved by keeping the `Related` checkpoint of the related-read work next to the children fields, keeping `state.Related = nil` in `start`, and merging the identifier words. The rebased line re-ran `mise run gate` and `mise run integration` green.
- Another agent has an unmerged change `mknszkwl feat(sync): read a paged child collection to its last page` (group E) that pages a child collection inside the parent's detail stage. It does not touch `dev` yet. My change gives `cycle.read` a slice of path values and adds the parent-scoped stage, so those two changes meet in `internal/sync/read.go`'s callers and in `detail_children.go`; the coordinator has to decide whether group E keeps its detail-stage paging or moves to `StoreParentPage`.
- Second rebase onto `dev` `b57c5a0f` (0076 failure log, 0091 registry read model, 0089 service orders), conflicts resolved by hand:
  - `internal/replica/receipts.go`: 0091 added the extent proof on the parent (`receipts_checked_at`, `receipts_revision`). The rule moved into the shared store as `childCollection.parentCheck`: the store reads `<prefix>_revision` with the parent, refuses a collection at or below it, and records `<prefix>_checked_at`/`_revision` when a collection completes. The receipts pass `"receipts"`; a child list that is an extent of its own passes nothing.
  - `internal/sync/cycle.go`: kept the `stageReference` constant of 0076 next to the new `StageChildren` case, and added `StageChildren` to `stageWord` so a failure logs the `children` stage word.
  - `internal/replica/registry_m.go`: kept the 0091 `entryType typedField` signature and the `enumValue`/`customEnum` fields, and applied the `payloadRelation` name of the refactor. Read every hunk; no line dropped.
  - `internal/replica/registry.go` and `typed_fields.go` merged without a conflict; checked by hand that `StoreParentPage`, `ParentColumn` and `updateAssignments` survive next to the 0091 `enum` fields.
- 0091 read model: `crm_actions` and `crm_annotations` appear in the MCP read model with their fields and relations and no edit in `internal/query`; `TestMCPReadParity` and `TestMCPReadRelationIndexes` pass for both. `date_type` is now an enum column (`typedField` with `enum` + `listEnum`, `CHECK (date_type <> '')`), so the read model publishes the contract scope and the reviewed slugs; the SQL projection comes from `enumSlug`, which moved from `registry_f.go` (as `invoiceEnum`) into `typed_fields.go` because the invoices and this group both use it. `TestCRMReadEnums` asserts the scope, the slug flag and that no other action column is an enum.
- The 0076 fix for Olist zero dates applies to the CRM timestamps too: `crmDate` and `crmTime` now return no value for `0000-00-00`, like `olistTemporal` in SQL. `TestCRMTime` covers it.
- Verified: unit tests for the decoders, the registry, `crmTime` and the numbered reference; `tests/integration/crm_detail_sync_test.go` covers the subject sweep of two parents, the action detail, the annotation, the marker route, the four foreign keys of `crm_actions` through `replica.CheckRelations`, the same Olist ID in two accounts, and a tombstone after two complete collections. `mise run gate` and `mise run integration` pass.

## Follow-ups

- The naming pass has no relation row for the `usuario` of a CRM annotation (`CrmUsuarioResumoModel` inside `CrmAnotacaoResponseModel`), and section 2.2 and 3.1 of `docs/replica-parity.md` do not name that edge. The inventory (`internal/vocabulary/vocabulary_gen.go`) has no item for it, so `crm_annotations` keeps the user in `raw` only. A review row plus a regenerated inventory would let it become `user_id`, like the two users of an action.
- The `idContato` of an action exists only in the child detail, and the list item does not carry it. A change to that contact therefore appears only when the list item changes; a rolling detail refresh (`Detail.Refresh`) would close that gap, at one request per action per cohort.
- The two child list routes document `dataInicial` and `dataFinal` on the creation date. The sync ignores them and sweeps every subject every cycle. An account with many CRM subjects should send the filter with an overlap window, as the orders and receivables lists do.
- The mirror does not answer `/crm/assuntos/{idAssunto}/acoes`, `/anotacoes` or `/marcadores` from the replica: `internal/query/mirror.go` has no case for them, so those reads still go to Olist. That belongs to a query-surface issue.
- `crm_actions.raw` holds the list item and `crm_actions.detail` the detail payload. The two other resources with a detail stage replace `raw` with the detail. Decide which one a child with its own detail route should keep, before a second resource needs the same answer.

## Result

Parity group O is replicated. `internal/storage/migrations/038_crm_detail.sql` adds `crm_actions`, `crm_annotations`, their `*_scan` tables, the `markers` and `markers_revision` columns of `crm_subjects`, the four foreign keys of an action (subject, contact, user, responsible user), the foreign key of an annotation (subject), and the two triggers that tombstone children of a deleted subject. `internal/replica/registry_o.go` registers both resources and attaches the marker route to the group C subject entry; `internal/replica/child_collection.go` holds the shared collection store.

A list route that names its parent is now a supported sync shape: set `StoreParentPage` on the spec and the cycle sweeps the parents of `spec.Parent` instead of reading one account-wide list (`internal/sync/children.go`). The acceptance criteria hold: typed columns for every documented field (money as `numeric`, dates as `timestamptz` in Brasília time with no documented format, `date_type` as the reviewed slug set `date`, `wait`, `as_soon_as_possible`, `undated`), `replica.CheckRelations` green for every reference, entries in `registry_o.go` with one call line in `init`, the four operations moved from `pending` to registered in `internal/sync/testdata/parity_exclusions.tsv`, `docs/replica-parity.md` marked `replicated`, and the integration test with the fake Olist. `mise run gate` and `mise run integration` are green.

Known gaps are the follow-ups above; the one that touches data is the missing relation row for the annotation user.

The coordinator accepted the parent-scoped sweep (`StoreParentPage`, `StageChildren`) and made the two-collection tombstone of `child_collection.go` the rule for every child collection. 0087 (group E) merges after this issue and adopts the same store and stage.

