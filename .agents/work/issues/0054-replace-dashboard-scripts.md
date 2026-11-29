# 0054: Replace the remaining dashboard scripts with Datastar or the server

- status: done
- agent: agent-1
- branch: issue/0054-no-dashboard-scripts
- depends-on: 0053
- touches: internal/admin (collect existing field errors), internal/web/assets (theme.js, form.js, copy.js), internal/web/components (theme toggle, copy button), internal/web (layout, forms), tests/integration/dashboard_add_test.go (notes-only rejection), .agents/skills/dashboard-ui
- docs: -

## Goal
D0060: Datastar is the only JavaScript in the dashboard. Three project scripts are left: `assets/theme.js` (theme choice), `assets/form.js` (client validation and the guard for changed forms) and `assets/copy.js` (copy to clipboard). Developer: investigate whether each one can be done natively in Datastar, or on the server with templ and Go. agent-4's first assessment is in the Follow-ups of `.agents/work/issues/0053-dashboard-in-place-navigation.md`.

## Acceptance criteria
- [x] Phase 1, investigation: for each script, list every behaviour it has today (read the code and the templates that use it), and for each behaviour say how Datastar attributes or actions, plain HTML and CSS, or a server round trip (templ and Go) can do it, with a small working prototype on your own demo and the evidence (what you checked, in which theme and width). Say what would be lost, if anything. For `form.js`: compare (a) client validation with Datastar signals per field and (b) server-only validation returned in place without a page load, including what the operator sees and how many requests. Check the first paint of the theme (no flash in Light, Dark and System, also on sign-in). Write the result and a recommendation as proposal `P0054-1`, commit it, and stop. Do not change product code in phase 1.
- [x] Phase 2, after the coordinator answers: replace the scripts as decided, delete the files, update the skill, with tests. Gate and integration green.

## Notes
- Every state-changing Datastar action uses the `post` helper in `internal/web/forms.go` (`retry: 'never'`, D0060).
- Issue 0055 moves Add account and Add credential into dialogs in parallel. Coordinate on the add forms through the coordinator.

## Log

- 2026-11-29 Phase 1. XERJ memory from issue 0036 led to a canvas test with CSS blocked in addition to a paint trace. XERJ found `internal/web/navigate.go:46` and `internal/web/assets/form.js:67`, which led to the existing shared dirty-form behavior. The `dashboard-ui` hit `datastarui/components/toast/toast_templ.go:92` showed local component state (DatastarUI `feb9af0c58ade31f8fefc1443b7e7e15ad413242`). The pinned `internal/web/assets/datastar.js` confirmed the event modifiers, signal and attribute updates, and the expression compiler's `Function` call. The initial sign-in prototype hit the strict CSP. The native POST prototype worked with JavaScript off and left the sign-in CSP in place.
- 2026-11-29 Ran `timeout 110s node .agents/scratch/0054/probe.mjs themes` and `timeout 75s node .agents/scratch/0054/probe.mjs forms guard copy` on demo port 8819. Both passed. The reports, screenshots, probe and `prototype.patch` are in `.agents/scratch/0054/` in `agent-1`. At 390 px the tabs wrap as recorded by 0053. The prototype was removed from the working copy. P0054-1 is open for the coordinator's decision.

- 2026-11-29 Phase 2 started on `dev` at `6e6fa90d` with both Add dialogs. P0054-1 is accepted. XERJ led to `internal/admin/accounts.go:80` and `internal/admin/accounts.go:231`. The account use cases return after the first field error. To report all errors and keep one set of rules, the use cases must collect the results of the existing validators before they write to storage. Implementation is blocked at the scope boundary outside `internal/web`.

- 2026-11-29 The coordinator approved `internal/admin` changes to collect existing validation errors in form order before writes. The account use cases use a shared collector. Credential creation already checks its one field before writing. No storage, policy, schema or CLI change is needed.
- 2026-11-29 Sent forms preview `35155fd7` to the coordinator. Tests confirm that a Datastar rejection sends field notes with no submitted values and that a plain POST returns a 400 page with all notes and only non-secret values. Chromium confirmed one POST per attempt, all errors, first-field focus, and preserved values in the new Add account dialog and direct form.
- 2026-11-29 Chromium measured 126 views across 390, 639, 640, 1024, 1440, 1920 and 2560 px in Light and Dark. No view had horizontal overflow. Add account inputs measured 40 px high. At 639 and 640 px the fields changed from one column to two. The dialog measured 1024 px wide on the three largest viewports. In the dialog, body contrast measured 17.41:1 in Light and 14.63:1 in Dark. Help text measured 6.12:1 and 6.43:1. Input borders measured 3.38:1 and 3.35:1 against the dialog surface. Keyboard focus entered the dialog and returned to the trigger. The pre-existing 390 px tab wrap is still visible.
- 2026-11-29 Chromium first-paint samples matched the saved or system palette on sign-in and Accounts in all 24 cases with CSS and Datastar blocked. The 75 sampled frames during tab changes stayed in the correct palette. Sign-in and signed-out 404 theme changes worked with scripts disabled. The plain Add forms and both Add dialogs passed. The Sync Add flow, two budget errors and the stacked credential editor passed. Keyboard copy worked on loopback and the selection fallback worked on plain HTTP. Reports and screenshots are under `.agents/scratch/0054/` in `agent-1`. The probe covered affected paths. It did not repeat all unrelated log, audit or permission scenarios or test other browsers.
- 2026-11-29 Integration found that `tests/integration/dashboard_add_test.go` asserted the old full-form patch and submitted name. The test now requires the note, error and focus markers, and checks that the rejection sends no form, input, submitted name or secret.
- 2026-11-29 `TestStateChangingActionsNeverRetry`, `mise run gate` and `mise run integration` passed. Integration ran on disposable PostgreSQL on loopback port 34329 and finished in 112.274 s. The demo and test database were stopped.

## Follow-ups

## Result

The dashboard uses Datastar for in-place form errors, the unsaved-changes guard, signed-in theme changes and token copy. Native POST handles theme choices on sign-in and signed-out 404. OAuth callback pages use the saved palette and have no theme control, so a theme change cannot navigate back to a one-time callback. The normal controls require no configuration. A signed-out theme change reloads the page. On a rejected form, a plain POST asks for a typed secret again. In-place errors clear on the next response.
