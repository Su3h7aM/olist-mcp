# 0141: Synthetic `<relation>_id` reference keys in replica queries

- status: done
- agent: agent-2
- branch: issue/0141-synthetic-reference-keys
- depends-on: -
- touches: internal/query/read_model.go, internal/query/read_schema.go, internal/query/compile.go, internal/query/compile_groups.go, internal/query/extent.go, internal/query/arguments.go, internal/query/dimensions.go, internal/query/plan.go, internal/query/execute.go, internal/query/*_test.go
- docs: docs/mcp.md

## Goal

Implement synthetic `<relation>_id` reference keys per D0085, D0086, `ARCH.md:145`, and `.agents/scratch/mcp-modules/plan.md` ("Reference keys of relations"): for every declared forward to-one relation of an entity (on roots and inside nested includes, never inverse/collection edges), expose a synthetic scalar field `edge.name + "_id"` returning the related record's account-local Olist ID under the owning entity's module grant — with no new replica columns, no target grant required, and no target payload columns leaked.

## Acceptance criteria

- [x] **Model & startup collision check (`internal/query/read_model.go`):** Expose synthetic `<relation>_id` (`edge.name + "_id"`, `read_model.go:186-195`) for every declared forward to-one relation (never inverse/collection edges, `read_model.go:176-215`), owned by the owning entity's module, inheriting `edge.fkObservation` (`read_model.go:196-205`). Startup verifies no synthetic `<relation>_id` collides with an existing data column OR with another synthetic `<relation>_id` on the same entity.
- [x] **Schema metadata (`internal/query/read_schema.go`):** Mark `<relation>_id` with `positiveID: true` and `x-single-account: true` (`read_schema.go:379`), and note partial-list freshness limit in field documentation (`internal/replica/order_references.go:41-48`).
- [x] **Compiler SQL path (`internal/query/compile.go`, `compile_groups.go`, `plan.go`):** For each requested `<relation>_id` (projected, filtered, or grouped), add a dedicated account-local `LEFT JOIN` pairing `account_id` and the entity's surrogate foreign key that selects/matches **only** `target.olist_id`. Skip target module grants, target fixed filters, target payload columns, and target freshness/initial-load checks. Keep owning-entity fixed filters intact; `LEFT JOIN` preserves rows with no matching reference. Update `scanColumns` (`compile.go:448-468`) to select the surrogate FK into `root_page` and lateral subqueries, and `groupStatement` (`compile_groups.go:24`) to resolve the join alias's `olist_id`.
- [x] **Filtering, grouping, and single-account enforcement (`internal/query/arguments.go`, `dimensions.go`):** `filterField` (`arguments.go:93`) accepts synthetic `<relation>_id` fields for `eq`/`in` only (empty `rangeKey`) via account-local `(account_id, olist_id)` lookup on the target. Enforce single-account rule for `where` and `group_by` (`dimensions.go:126-135`). For synthetic `<relation>_id` fields, `dimensions.go:130-133` skips the root `entity.businessKey()` suggestion and returns `"Select one account to use this field."` (never leaking a denied target's business key).
- [x] **Null and tombstone rules:** Return `NULL` when the row has no stored surrogate key or the target row is absent; return the stored `olist_id` for a tombstoned target whose surrogate key still resolves.
- [x] **Coverage pruning & cursor change counts (`internal/query/extent.go`, `execute.go`):**
  - Omit synthetic `<relation>_id` predicates from coverage pruning (`extent.go:21,91`) so coverage never compares an Olist ID against a surrogate `foreignKey`; keep owner observation checks intact.
  - Whenever a query projects, filters, or groups on `<relation>_id`, add the target table's existing change counter (`readDependency` in `extent.go:123-147`) to the cursor dependency list — without target grants, fixed filters, or freshness checks. Queries not using `<relation>_id` do not track the target table.
- [x] **Tests:** List, detail, and nested-include reads without target grant return `<relation>_id`; `include: customer` and `customer.*` in `where`/`group_by` stay denied without target grant; with target grant, `include` works; `where` (`eq`/`in`) and `group_by` on `customer_id` work for one account (including NULL-reference counts, tombstoned targets, date-window coverage proofs, owned-root predicates with surrogate PK != Olist ID, grouped cursor pages across target identity changes, missing targets later resolving, and conservative target-table invalidation vs unaffected queries without `<relation>_id`) and reject across two accounts without leaking business keys; duplicate Olist IDs across accounts stay isolated; target fixed filters and freshness are ignored; SQL inspection confirms no target payload columns are selected; startup collision check tested for both data-column and sibling-synthetic collisions.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11, "Reference keys of relations") and `ARCH.md:145` (already amended for D0086).
- Do **not** touch `internal/query/typed_request.go`, `internal/policy/`, `internal/storage/`, `internal/admin/`, `internal/web/`, or `internal/catalog/` — issue `0140` runs in parallel in those files.
- Keep `plan.Owner` fixed-filter inheritance on `order_items` (`plan.go:324-336`, `compile.go:88-92`) intact and add a regression test confirming `order_items` enforces `orders` fixed filters.
- Run only focused tests (`go test -race ./internal/query/...` and `mise run check`).

## Log

- The coordinator approved changes to `internal/query/descriptor.go` and other query files, except `typed_request.go` and its dedicated tests.

- Implemented model metadata, account-local SQL lookups, single-account validation, coverage pruning, and target change-counter dependencies. Query unit tests cover SQL shape, grant rejection, collisions, observations, dependencies, and the owned-root filter.
- The coordinator approved `tests/integration/synthetic_reference_keys_test.go`. PostgreSQL tests cover projections, filters, groups, target permissions and freshness, tombstones, missing targets, cursor invalidation, and window coverage.
- Adding reference fields takes the orders field choices above `maxArgumentChoices`, so invalid-field diagnostics now say "Call describe for the allowed values."
- `scanColumns` already selects the surrogate foreign key through the synthetic field's `column`.
- Full `mise run gate` runs at coordinator merge time.
- Verification passed: `go test -race ./internal/query/...`, `mise run lint`, and the targeted PostgreSQL integration tests. `mise run check` is unavailable because there is no `check` task.

## Follow-ups

- Issue 0144 must describe the reference-ID existence probe permitted by D0086.

## Result

Forward to-one relations expose account-local `<relation>_id` fields for projection, filtering, and grouping. The target grant, filters, and freshness do not gate these fields. Filters and groups require one account. Target changes invalidate cursors for queries that use a reference field. The coordinator will add the security note to the MCP documentation.
