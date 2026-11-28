# 0036: Dashboard layout width, navigation without flash, row detail in a dialog

- status: open
- agent: -
- branch: issue/0036-dashboard-layout
- depends-on: -
- touches: internal/web, .agents/skills/dashboard-ui, .agents/skills/dashboard-ui-review, tests/dashboarddemo
- docs: README.md

## Goal
Developer review of the dashboard (issues 0020 and 0035) on 2026-11-28. The pages follow the DatastarUI look, but three problems hurt the use on real screens.

1. **Width.** The main content is too narrow on large screens. The dashboard must work well on a phone and also use the space of a large desktop or ultrawide monitor. It must not stretch to the full screen width (long lines and wide tables are bad too): it uses a sensible maximum width and the space it has. Tables, lists and forms must be easy to read and use at every width.
2. **Navigation flash.** Switching between the top tabs looks like a page reload, with a short flash: the developer sees the light theme for a moment before the dark theme. Find the real cause (full reload, theme applied late, or both) and remove the flash. Switching sections must feel immediate and steady, in every theme, with no flash on first load either.
3. **Row detail.** Clicking a row in a list opens a separate page, and the operator must go back to the list. This happens in the access log and in the credentials list, and the same rule holds for every list (accounts, audit, sync). The detail must open in a modal dialog over the list, so the operator keeps the list, its filters and the live view. The detail stays reachable by its own URL (a link or a reload shows it). A long form that does not fit a dialog well (for example the permission editor) may keep its own view; say which and why.

**Simplicity (developer rule).** The stack (Go, templ, Datastar) was chosen because it allows simple, efficient and robust code and a simple, efficient and robust interface. Prefer the simplest solution that meets the goal: server-rendered HTML, Datastar attributes and server-sent patches, native elements (`<dialog>`). No client-side framework, no custom JavaScript layer, no complex state. Fewer moving parts wins over a clever solution.

## Acceptance criteria
- [ ] Width: the content uses a maximum width that suits each page type (tables can be wider than forms), and the layout changes arrangement between phone, tablet, desktop and ultrawide. Measured at 390, 640, 1024, 1440, 1920 and 2560 px (add the last two to the review skill).
- [ ] No flash: the cause is shown with evidence (for example network and paint traces); theme is set before first paint; tab switches show no theme change and no layout jump. Checked on first load, on tab switch, in Light, Dark and System.
- [ ] Row detail in a dialog in the access log, the credentials list and every other list that follows the dialog rules of `dashboard-ui` (focus trap, Escape, focus returns to the row, keyboard reachable), with its own URL; the live view and the filters are kept while it is open and after it closes.
- [ ] `dashboard-ui` gets the new rules (width per page type, no theme flash, row detail in a dialog, simplest solution first) and `dashboard-ui-review` the new widths and the flash check, in the same change.
- [ ] Handler tests; UI review evidence; gate green.

## Notes
If the navigation fix needs a change in how the dashboard loads pages (for example partial updates with Datastar instead of full page loads), write a proposal first; a fix of the theme timing alone needs none.

## Log

## Follow-ups

## Result
