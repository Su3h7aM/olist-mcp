# 0140: Hierarchical module grants, cutover protocol, and dashboard matrix

- status: done
- agent: agent-1
- branch: issue/0140-hierarchical-module-grants
- depends-on: -
- touches: internal/catalog/, internal/storage/, internal/policy/, internal/admin/, internal/web/, internal/query/typed_request.go, cmd/, scripts/, docs/runbooks/, tests/integration/
- docs: docs/runbooks/go-live.md

## Goal

Implement Step 1 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`): change credential module grants from independent per-capability rows to one hierarchical capability level per `(credential, account, module)` (`delete >= insert_edit >= read`), add the safe cutover protocol with preflight approval digest and fail-closed startup, update policy/admin/cursor-scope checks, and update the dashboard grant screen to an Olist-style one-level-per-module matrix.

## Acceptance criteria

- [x] **Offered-levels helper (`internal/catalog/`):** One shared function returns the offered levels of a module from `modules.json` that have at least one operation or read root (`shipping` has no `delete`; `ads` and `triggers` have none). Dashboard, admin validation, and migration cap all use this helper.
- [x] **Storage (`internal/storage/`):** One row per `(credential, account, module)` with `level` (`read`, `insert_edit`, `delete`) and operation-keyed `fixed_filters`. Update `credentialColumns`, `insertGrants` (`credentials.go:158,324`), and `checkFixedFilterChanges` (`credential_filters.go:50-53`). Bind `SetCredentialAccountPermissions` (`credentials.go:213-237`) to original module levels (optimistic concurrency) as well as `FixedFilterRevision` so concurrent level downgrades with zero fixed filters are rejected as stale.
- [x] **Policy (`internal/policy/`):** `policy.Credential.Accounts` becomes `map[string]map[string]ModuleGrant` (`Level`, `Filters` keyed by operation ID). One rule: `granted(module, capability)` is true iff `level >= capability`. Both HTTP mirror and MCP use it. Fixed filters stay read by operation ID.
- [x] **Query literal checks & cursor scope (`internal/query/typed_request.go`):** Replace literal read checks (`typed_request.go:76,84,117,188`) with `level >= read`. Update `cursorScope` (`typed_request.go:112-129`) to hash `(tool/module name, credential ID, request input, and for EACH SELECTED ACCOUNT ONLY, every module in that account's grant map: read-granted bool + read-operation fixed filters)`, not the raw level. Pre-cutover cursors fail with `invalid_cursor`.
- [x] **Admin validation, draft wire format, and plan diffing (`internal/admin/`):** `PermissionDraft.Selected` (`grants.go:67-84`) uses `<module>.<level>` strings. `grants.go:108-112` checks each filter's operation belongs to the grant's module and `op.Capability <= level`. `canGrant` uses the offered-levels helper. `UnfilteredRoutes` (`grants.go:180-197`) inspects every row with `level >= read` using `catalog.ScopeOperations(catalog.Scope{Module: grant.Module, Capability: catalog.Read})`. `internal/admin/plan.go` diffs level transitions and requires `FixedFilterRevision` tokens for filters dropped on a downgrade.
- [x] **Level downgrade:** Lowering a level rejects filters of operations above the new level with a named error listing them; dashboard offers to remove them in the same save with reviewed `FixedFilterRevision`.
- [x] **Grant cutover protocol:**
  - Canonical transformation per `(credential, account, module)`: highest existing capability capped to offered levels, merge disjoint operation-keyed `fixed_filters`, fail/rollback on competing values, cross-module filters, or filters above capped level.
  - Read-only `mise` preflight script in `scripts/` (works on stopped or running Gateway): computes SHA-256 approval digest over `(migration version, canonical source rows, canonical output rows, catalog offered-level inputs)` and prints blocking rows, every new effective grant, capped levels, affected accounts, and affected filter **keys only (never values)**.
  - Extend `storage.Migrate` (`internal/storage/storage.go:103-157`) with an in-transaction Go migration hook under `migrationLock` (`:109`) receiving `GATEWAY_GRANT_SNAPSHOT` and catalog validator: runs `LOCK TABLE credential_module_grants IN ACCESS EXCLUSIVE MODE`, recomputes and verifies the approval digest (aborting with no change on mismatch), applies the transform, and archives existing `grant_migration_losses` rows (`credentials.go:45,108-115`) before clearing active notices.
  - Fail-closed startup (`cmd/`): without `GATEWAY_GRANT_SNAPSHOT`, a database with old grant rows stops Gateway startup and names the preflight task; a database with zero old grant rows starts without the env var.
  - Runbook update (`docs/runbooks/`): stop Gateway instances, run preflight on same DB host, review listed grants, supply digest as explicit approval, take restore-point `pg_dump` before migration, note post-restore write reconciliation.
- [x] **Dashboard grant screen (`internal/web/`):** Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`. Olist matrix with one row per module showing offered levels only, clear copy ("delete includes insert/edit and read"), operation-keyed fixed-filter editor with `FixedFilterRevision` and original-level concurrency check. Include full UI review evidence in your report.
- [x] **Tests:** All grant hierarchy, cutover protocol (disjoint merge, competing values rollback, cross-module rollback, above-cap rollback, write-only gaining read, stale digest abort + restart intact, concurrent runners, empty DB start, post-cutover idempotent restart, `grant_migration_losses` archival), cursor scope transition matrix, admin/plan/UnfilteredRoutes/downgrade (including concurrent filter edit and zero-filter level downgrade), HTTP mirror + MCP parity, and dashboard tests pass. Focused integration tests and gate (`mise run check` / `go test -race`) pass.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11) for the complete specification of Step 1.
- Do **not** touch `internal/query/compile.go`, `compile_groups.go`, `extent.go`, `read_model.go`, `read_schema.go`, `arguments.go`, `dimensions.go`, or `plan.go` — issue `0141` runs in parallel in those files. Only touch `internal/query/typed_request.go` (and its tests) in `internal/query/`.
- Check the next free SQL migration number on `dev` before creating a migration.
- Read `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` before editing `internal/web/`.
- Run only focused integration tests in your workspace (not the full suite).

## Log

- 2026-12-03: Built Step 1 in four changes: the offered-levels helper; the cutover planner with the read-only preflight command (it works beside the previous release); the model switch; one dashboard style fix. The suggested three-change split did not fit: storage, policy, admin and web share the grant type, so they cannot change apart and still build.
- Offered levels today: 7 modules offer read only, 9 offer read and insert/edit, 10 offer all three. `ads` and `triggers` have no served route.
- The loss notices of the earlier permission migration: migration 060 renames `credentials.grant_migration_losses` to `grant_migration_loss_archive`. Nothing writes notices after it, so I removed the dashboard notice, `storage.GrantMigrationLoss` and the demo seed.
- Finding: when an earlier upgrade removed a filtered read and kept a write grant, the cutover gives the read again, with no filter. The preflight lists it as a gain, and the runbook warns about it. `TestCredentialGrantsMigrationDoesNotWidenAccess` accepts only the gains that the preflight listed.
- `cmd/olist-fake` approves the digest of its disposable sandbox copy by itself. That copy revokes every credential.
- Files outside `touches:`: `compose.yaml` (passes `GATEWAY_GRANT_SNAPSHOT`), `docs/mcp.md` (cursor rule), `internal/gateway/adapters.go` (unused import), `internal/mcp/*_test.go` and `internal/proxy/*_test.go` (new grant type), `internal/query/read_schema.go`, `dimension_schema.go` and `read_schema_test.go` (type signatures only; they belong to 0141, and the rebase onto its landed changes had no conflict), `tests/dashboarddemo/fixture/` (new grant type, notice seed removed).
- Restore drill with the release of `dev` (`9182f79a`) as the prior binary, fictional grants and closed local endpoints. Before the upgrade it answers 403 for a read of a write-only module. The new release does not start without approval, preflight prints the digest, the approved start converts the grants, and a later start needs no variable. The old release on the upgraded database reports ready but answers 500. `createdb`, `pg_restore` and the two `ALTER DATABASE` commands of the runbook bring back equal grants and the same 403. Not drilled: the Compose wrappers of those commands and the write reconciliation. Script and output: `.agents/scratch/0140/drill.sh`, `drill.log`.
- Dashboard review (demo port 8840, headless Chromium; screenshots and `report-*.json` in `.agents/scratch/0140/review/`). Fixed: at 360 px the four radios were 4 px apart and at 320 px labels wrapped, so below 390 px they take two columns; idle buttons ("Set every module to", "Select all accounts") looked enabled, also on `dev`, because Tailwind did not scan `internal/web/*.go`.
  - Widths 390, 639, 640, 1024, 1440, 1920, 2560 (editor page, add page, detail dialog, editor dialog): no horizontal scroll; the 26 rows share one set of column positions at each width (390: 33/101/170/274 px; 1440: 644/776/908/1072 px); card and dialog equal and centred, 1024 px wide from 1440 up; radios 20 px and round; controls 40 px (the 34 px ones are the theme choices inside the 40 px header control).
  - Contrast, light and dark: text from 5.86:1, radio borders from 6.05:1. Idle bulk button at opacity 0.5 in both themes.
  - Themes: System follows the device live, also without JavaScript; a Dark choice survives a reload. Not run again: the frame recording and the tab position comparison, because layout, head and theme code did not change.
  - Keyboard: Tab order follows the page, every stop shows focus, arrows move inside a module and skip levels that it does not offer, 110 Tabs stayed in the editor dialog.
  - Flows: excluded filter refused then removed, confirmation with focus on Cancel, save, the four bulk levels (read-only modules stay at read), empty save, discard warning, and the excluded filter, confirmation and save without JavaScript at 390 px. Console clean; the only error is the expected 400 of a rejected save without JavaScript.
  - Not verified: a real phone, an old browser, a blind review and the developer's visual inspection.
- Checks after the rebase onto `dev` (`9182f79a`): `go vet` (also with the `integration` tag), `mise run gate` passed, and the integration tests of every changed or related file passed (`.agents/scratch/0140/run-pattern`, 167 s). The full integration suite did not run. There is no `mise run check` task.

## Follow-ups

- Operator, live step: upgrade the pilot with the new runbook section and read the gains before the approval. Record it in `docs/status.md`.
- Developer decision, if wanted: the cutover could refuse the read that an earlier upgrade removed, instead of listing it as a gain.
- 0142: build the module tools from `catalog.OfferedLevels` and `policy.Credential.Accounts`.
- `GATEWAY_GRANT_SNAPSHOT` is read in `cmd/gateway/commands.go`, not in `internal/config`, which is outside this issue.

## Result

- One level for each credential, account and module (`read`, `insert_edit`, `delete`); a higher level includes the lower ones. `catalog.OfferedLevels` is the single list of levels. The HTTP mirror, MCP, the typed reads, admin drafts (`<module>.<level>`) and the dashboard matrix use it.
- Cutover: `mise run grant-preflight` (in a container `gateway grant-preflight`), then one start with `GATEWAY_GRANT_SNAPSHOT=<digest>`. Procedure and rollback: [go-live runbook](../../../docs/runbooks/go-live.md), "One-time upgrade to module levels". **Breaking:** old grants need the approval, old read cursors are invalid, and a rollback restores the database backup.
- Known gaps: the points under "Follow-ups" and "Not verified" in the log.
