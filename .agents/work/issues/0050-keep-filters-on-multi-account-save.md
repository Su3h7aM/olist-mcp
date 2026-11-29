# 0050: A permission save never drops a fixed filter it did not show

- status: done
- agent: agent-2
- branch: issue/0050-keep-fixed-filters
- depends-on: 0048
- touches: internal/admin (grants, credentials), internal/web (permissions save path), internal/storage (credential grants, only if the fix needs it), tests/integration
- docs: -

## Goal
Found by code reading during 0049 (P0049-1), not confirmed by a test: when the operator saves the permission editor with several accounts selected, a fixed filter of an account that the editor did not load can be removed without a word. Removing a fixed filter widens what a credential may read (D0041: fixed filters are always applied and never overridable), so this is a security bug.

## Acceptance criteria
- [x] A test (integration, with PostgreSQL) reproduces the loss first, or proves that it cannot happen. Record the result in the log.
- [x] If it happens: fix it at the root, so no save path can remove or change a fixed filter that the operator did not see and change. Prefer refusing the save with a clear form error over a silent merge.
- [x] The audit row of a save names every filter that changed.
- [x] Gate and integration green.

## Notes
- 0049 phase 2 will redesign this editor later; keep the fix in the save path and the model, so the redesign inherits it.

## Log

- XERJ identified `internal/web/permissions.go:28`, `internal/storage/credentials.go:211`, and `internal/web/credentials_test.go:269`. Read the save path, the store and the tests in this workspace.
- Before the fix, `TestDashboardPermissionSaveKeepsUnseenFixedFilters` failed against PostgreSQL. The dashboard returned 303 and removed `situacao` from `empresa_02` when the form loaded only `empresa_01`. After the fix, the test passes. It also checks stale submissions, omitted fields, reviewed edits and removals, and exact audit entries.
- The editor sends a revision for each stored filter it can display. The grant save checks the revisions for changed filters under the credential lock. A rejected save keeps the submitted values and revisions. The audit row lists only the account, operation and parameter of each changed filter.
- `TestCredentialAccountPermissionsPostgres` confirms that a scoped save keeps legacy filters without an account. The Gateway applies grants only within an assigned account.
- `TestCredentialGrantsMigration` seeds the old schema directly and confirms that prior audit rows survive the audit column migration.
- Chromium checked the error from 390 to 2560 px in Light and Dark. The card stayed aligned with the header, the Save button stayed 40 px high and there was no horizontal scroll. The alert received focus and its minimum text contrast was 6.65:1. The same error worked with JavaScript off. Screenshots and measurements are in `.agents/scratch/0050/`. The review covered the permission save error.

## Follow-ups

- Issue 0049 can reuse the filter revisions in the permission editor redesign. If the current editor cannot display a legacy filter, a scoped save refuses to change it.

## Result

The permission editor refuses to replace or remove a fixed filter unless the form showed its current value. Open each account separately to review and change its filters. The save writes its filter changes to `admin_audit.fixed_filters_changed` in the grant transaction.

`mise run gate` and `mise run integration` passed on `dev` at `0090510f` with this change on top. The integration suite used isolated PostgreSQL and fictional accounts. The focused storage and integration race tests passed too.
