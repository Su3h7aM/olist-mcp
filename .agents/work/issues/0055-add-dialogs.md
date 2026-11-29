# 0055: Add account and Add credential open a dialog

- status: done
- agent: agent-2
- branch: issue/0055-add-dialogs
- depends-on: 0053
- touches: internal/web (accounts, credentials, sync page button, detail and dialog code), tests/integration (dashboard), tests/dashboarddemo
- docs: -

## Goal
Developer: the buttons "Add account" (Accounts page and Sync page) and "Add credential" still go to a new page (`/add`). They must open a dialog: a dialog to create the account, and on the Credentials page a dialog to create the credential. D0059 (the dashboard is one application; work on one object stays in one dialog) and D0060 (only Datastar as JavaScript).

## Acceptance criteria
- [x] Each Add button opens a dialog over the current page, in place, with the same dialog component, width rule and fitted height as the credential dialog (0049).
- [x] Validation errors show inside the dialog, with the entered values kept (except secrets). The unsaved-changes guard works as in the other dialogs.
- [x] After a successful create, the dialog shows what follows naturally in the same dialog: for an account, its detail with the next step (authorize in Olist); for a credential, the one-time token and then its detail with "Add access". Closing returns to the list, which shows the new item without a page reload.
- [x] The old add URLs still work as a full page for a direct link and without JavaScript (one template for both, as in 0053).
- [x] Every state-changing action uses the `post` helper (`retry: 'never'`).
- [x] Review evidence from `dashboard-ui-review` (Light, Dark, 390 to 2560 px, keyboard, focus return). Gate and integration green.

## Notes
- Issue 0054 (agent-1) only investigates the remaining scripts in its first phase and changes no product code; do not change `assets/form.js` here beyond what the dialog needs, and say so in the log if you must.

## Log

- 2026-11-29: Reused the wide row dialog, its content swap and its POST helper. XERJ hits read in this workspace: `olistmcp-src internal/web/components/layout.go:25` (`WideDialog`), `internal/web/detail.go:35` (`dialogPost`), `internal/web/detail.go:63` (`showDetail`), and `internal/web/forms.go:191` (`post`).
- Accounts, Sync, and Credentials patch their lists after creation. Sync keeps the Add account link in its heading after the first creation so the modal can return focus to it.
- Preview check: `go test -race ./internal/web/...` and Chromium flow checks passed. Preview commit `1c135fd5` was sent to the coordinator before the full review.
- Review evidence is in `.agents/scratch/0055/` (`flows.mjs`, `review.mjs`, `report.json`, screenshots). Checked Light and Dark at 390, 639, 640, 1024, 1440, 1920 and 2560 px. Controls are 40 px high, the dialog caps at 1024 px, the header and list edges differ by 0 px, and the tested surfaces have no horizontal scroll. Minimum measured ratios are 6.12:1 for text and 3.35:1 for input borders. At a 390 × 350 px viewport, the account dialog is 350 px high and scrolls inside.
- Keyboard focus starts at the heading, stays out of the background, and returns to the Add link on close. Corrected the order of stacked buttons to match tab order. Checked unsaved prompts, a rejected account create, the same dialog through successful creation, list and filter updates, System theme changes, a Ctrl+click fallback, no-script links and no-script credential creation. No console errors. Paint-frame capture, assistive technology, and physical devices were outside these checks.
- `TestDashboardAddDialogs` covers both account dialog origins and the credential flow against PostgreSQL, including retry settings, validation responses, no secret in rejection responses, and the full-page GET fallback. `mise run gate` passed. `mise run integration` passed in 99.958 s. Logs are `gate-final.log` and `integration-final.log` in `.agents/scratch/0055/`.

## Follow-ups

- Coordinator: update the dashboard skill's Row detail section. Its last sentence still describes the two Add forms as separate views only.

## Result

Add account opens a wide dialog from Accounts and Sync. Saving shows the account detail with Authorize in Olist. Add credential opens the same dialog component from Credentials. Saving shows the one-time token, and Continue shows the credential detail with Add access when there are accounts to grant. Closing the dialog restores the originating list and focus, with the new row already present. `/add` and `/credentials/add` also serve full pages for direct links and use without JavaScript.
