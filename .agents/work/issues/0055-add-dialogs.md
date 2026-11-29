# 0055: Add account and Add credential open a dialog

- status: open
- agent: agent-2
- branch: issue/0055-add-dialogs
- depends-on: 0053
- touches: internal/web (accounts, credentials, sync page button, detail and dialog code), tests/integration (dashboard), tests/dashboarddemo
- docs: -

## Goal
Developer: the buttons "Add account" (Accounts page and Sync page) and "Add credential" still go to a new page (`/add`). They must open a dialog: a dialog to create the account, and on the Credentials page a dialog to create the credential. D0059 (the dashboard is one application; work on one object stays in one dialog) and D0060 (only Datastar as JavaScript).

## Acceptance criteria
- [ ] Each Add button opens a dialog over the current page, in place, with the same dialog component, width rule and fitted height as the credential dialog (0049).
- [ ] Validation errors show inside the dialog, with the entered values kept (except secrets). The unsaved-changes guard works as in the other dialogs.
- [ ] After a successful create, the dialog shows what follows naturally in the same dialog: for an account, its detail with the next step (authorize in Olist); for a credential, the one-time token and then its detail with "Add access". Closing returns to the list, which shows the new item without a page reload.
- [ ] The old add URLs still work as a full page for a direct link and without JavaScript (one template for both, as in 0053).
- [ ] Every state-changing action uses the `post` helper (`retry: 'never'`).
- [ ] Review evidence from `dashboard-ui-review` (Light, Dark, 390 to 2560 px, keyboard, focus return). Gate and integration green.

## Notes
- Issue 0054 (agent-1) only investigates the remaining scripts in its first phase and changes no product code; do not change `assets/form.js` here beyond what the dialog needs, and say so in the log if you must.

## Log

## Follow-ups

## Result
