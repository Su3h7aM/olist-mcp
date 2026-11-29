# 0050: A permission save never drops a fixed filter it did not show

- status: open
- agent: agent-2
- branch: issue/0050-keep-fixed-filters
- depends-on: 0048
- touches: internal/admin (grants, credentials), internal/web (permissions save path), internal/storage (credential grants, only if the fix needs it), tests/integration
- docs: -

## Goal
Found by code reading during 0049 (P0049-1), not confirmed by a test: when the operator saves the permission editor with several accounts selected, a fixed filter of an account that the editor did not load can be removed without a word. Removing a fixed filter widens what a credential may read (D0041: fixed filters are always applied and never overridable), so this is a security bug.

## Acceptance criteria
- [ ] A test (integration, with PostgreSQL) reproduces the loss first, or proves that it cannot happen. Record the result in the log.
- [ ] If it happens: fix it at the root, so no save path can remove or change a fixed filter that the operator did not see and change. Prefer refusing the save with a clear form error over a silent merge.
- [ ] The audit row of a save names every filter that changed.
- [ ] Gate and integration green.

## Notes
- 0049 phase 2 will redesign this editor later; keep the fix in the save path and the model, so the redesign inherits it.

## Log

## Follow-ups

## Result
