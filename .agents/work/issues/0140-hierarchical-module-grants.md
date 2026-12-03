# 0140: Hierarchical module grants, cutover protocol, and dashboard matrix

- status: in-progress
- agent: agent-1
- branch: issue/0140-hierarchical-module-grants
- depends-on: -
- touches: internal/catalog/, internal/storage/, internal/policy/, internal/admin/, internal/web/, internal/query/typed_request.go, cmd/, scripts/, docs/runbooks/, tests/integration/
- docs: docs/runbooks/go-live.md

## Goal

Implement Step 1 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`): change credential module grants from independent per-capability rows to one hierarchical capability level per `(credential, account, module)` (`delete >= insert_edit >= read`), add the safe cutover protocol with preflight approval digest and fail-closed startup, update policy/admin/cursor-scope checks, and update the dashboard grant screen to an Olist-style one-level-per-module matrix.

## Acceptance criteria

- [ ] **Offered-levels helper (`internal/catalog/`):** One shared function returns the offered levels of a module from `modules.json` that have at least one operation or read root (`shipping` has no `delete`; `ads` and `triggers` have none). Dashboard, admin validation, and migration cap all use this helper.
- [ ] **Storage (`internal/storage/`):** One row per `(credential, account, module)` with `level` (`read`, `insert_edit`, `delete`) and operation-keyed `fixed_filters`. Update `credentialColumns`, `insertGrants` (`credentials.go:158,324`), and `checkFixedFilterChanges` (`credential_filters.go:50-53`). Bind `SetCredentialAccountPermissions` (`credentials.go:213-237`) to original module levels (optimistic concurrency) as well as `FixedFilterRevision` so concurrent level downgrades with zero fixed filters are rejected as stale.
- [ ] **Policy (`internal/policy/`):** `policy.Credential.Accounts` becomes `map[string]map[string]ModuleGrant` (`Level`, `Filters` keyed by operation ID). One rule: `granted(module, capability)` is true iff `level >= capability`. Both HTTP mirror and MCP use it. Fixed filters stay read by operation ID.
- [ ] **Query literal checks & cursor scope (`internal/query/typed_request.go`):** Replace literal read checks (`typed_request.go:76,84,117,188`) with `level >= read`. Update `cursorScope` (`typed_request.go:112-129`) to hash `(tool/module name, credential ID, request input, and for EACH SELECTED ACCOUNT ONLY, every module in that account's grant map: read-granted bool + read-operation fixed filters)`, not the raw level. Pre-cutover cursors fail with `invalid_cursor`.
- [ ] **Admin validation, draft wire format, and plan diffing (`internal/admin/`):** `PermissionDraft.Selected` (`grants.go:67-84`) uses `<module>.<level>` strings. `grants.go:108-112` checks each filter's operation belongs to the grant's module and `op.Capability <= level`. `canGrant` uses the offered-levels helper. `UnfilteredRoutes` (`grants.go:180-197`) inspects every row with `level >= read` using `catalog.ScopeOperations(catalog.Scope{Module: grant.Module, Capability: catalog.Read})`. `internal/admin/plan.go` diffs level transitions and requires `FixedFilterRevision` tokens for filters dropped on a downgrade.
- [ ] **Level downgrade:** Lowering a level rejects filters of operations above the new level with a named error listing them; dashboard offers to remove them in the same save with reviewed `FixedFilterRevision`.
- [ ] **Grant cutover protocol:**
  - Canonical transformation per `(credential, account, module)`: highest existing capability capped to offered levels, merge disjoint operation-keyed `fixed_filters`, fail/rollback on competing values, cross-module filters, or filters above capped level.
  - Read-only `mise` preflight script in `scripts/` (works on stopped or running Gateway): computes SHA-256 approval digest over `(migration version, canonical source rows, canonical output rows, catalog offered-level inputs)` and prints blocking rows, every new effective grant, capped levels, affected accounts, and affected filter **keys only (never values)**.
  - Extend `storage.Migrate` (`internal/storage/storage.go:103-157`) with an in-transaction Go migration hook under `migrationLock` (`:109`) receiving `GATEWAY_GRANT_SNAPSHOT` and catalog validator: runs `LOCK TABLE credential_module_grants IN ACCESS EXCLUSIVE MODE`, recomputes and verifies the approval digest (aborting with no change on mismatch), applies the transform, and archives existing `grant_migration_losses` rows (`credentials.go:45,108-115`) before clearing active notices.
  - Fail-closed startup (`cmd/`): without `GATEWAY_GRANT_SNAPSHOT`, a database with old grant rows stops Gateway startup and names the preflight task; a database with zero old grant rows starts without the env var.
  - Runbook update (`docs/runbooks/`): stop Gateway instances, run preflight on same DB host, review listed grants, supply digest as explicit approval, take restore-point `pg_dump` before migration, note post-restore write reconciliation.
- [ ] **Dashboard grant screen (`internal/web/`):** Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`. Olist matrix with one row per module showing offered levels only, clear copy ("delete includes insert/edit and read"), operation-keyed fixed-filter editor with `FixedFilterRevision` and original-level concurrency check. Include full UI review evidence in your report.
- [ ] **Tests:** All grant hierarchy, cutover protocol (disjoint merge, competing values rollback, cross-module rollback, above-cap rollback, write-only gaining read, stale digest abort + restart intact, concurrent runners, empty DB start, post-cutover idempotent restart, `grant_migration_losses` archival), cursor scope transition matrix, admin/plan/UnfilteredRoutes/downgrade (including concurrent filter edit and zero-filter level downgrade), HTTP mirror + MCP parity, and dashboard tests pass. Focused integration tests and gate (`mise run check` / `go test -race`) pass.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11) for the complete specification of Step 1.
- Do **not** touch `internal/query/compile.go`, `compile_groups.go`, `extent.go`, `read_model.go`, `read_schema.go`, `arguments.go`, `dimensions.go`, or `plan.go` — issue `0141` runs in parallel in those files. Only touch `internal/query/typed_request.go` (and its tests) in `internal/query/`.
- Check the next free SQL migration number on `dev` before creating a migration.
- Read `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` before editing `internal/web/`.
- Run only focused integration tests in your workspace (not the full suite).

## Log

## Follow-ups

## Result
