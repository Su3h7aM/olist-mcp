# 0054: Replace the remaining dashboard scripts with Datastar or the server

- status: open
- agent: agent-1
- branch: issue/0054-no-dashboard-scripts
- depends-on: 0053
- touches: internal/web/assets (theme.js, form.js, copy.js), internal/web/components (theme toggle, copy button), internal/web (layout, forms), .agents/skills/dashboard-ui
- docs: -

## Goal
D0060: Datastar is the only JavaScript in the dashboard. Three project scripts are left: `assets/theme.js` (theme choice), `assets/form.js` (client validation and the guard for changed forms) and `assets/copy.js` (copy to clipboard). Developer: investigate whether each one can be done natively in Datastar, or on the server with templ and Go. agent-4's first assessment is in the Follow-ups of `.agents/work/issues/0053-dashboard-in-place-navigation.md`.

## Acceptance criteria
- [ ] Phase 1, investigation: for each script, list every behaviour it has today (read the code and the templates that use it), and for each behaviour say how Datastar attributes or actions, plain HTML and CSS, or a server round trip (templ and Go) can do it, with a small working prototype on your own demo and the evidence (what you checked, in which theme and width). Say what would be lost, if anything. For `form.js`: compare (a) client validation with Datastar signals per field and (b) server-only validation returned in place without a page load, including what the operator sees and how many requests. Check the first paint of the theme (no flash in Light, Dark and System, also on sign-in). Write the result and a recommendation as proposal `P0054-1`, commit it, and stop. Do not change product code in phase 1.
- [ ] Phase 2, after the coordinator answers: replace the scripts as decided, delete the files, update the skill, with tests. Gate and integration green.

## Notes
- Every state-changing Datastar action uses the `post` helper in `internal/web/forms.go` (`retry: 'never'`, D0060).
- Issue 0055 moves Add account and Add credential into dialogs in parallel. Coordinate on the add forms through the coordinator.

## Log

## Follow-ups

## Result
