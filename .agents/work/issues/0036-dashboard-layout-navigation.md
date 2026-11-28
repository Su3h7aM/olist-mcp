# 0036: Dashboard layout width, navigation without flash, access log detail in a dialog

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
3. **Access log detail.** Clicking a log row opens a separate page, and the operator must go back to the list. The detail must open in a modal dialog over the list, so the operator keeps the list, its filters and the live view. The detail stays reachable by its own URL (a link or a reload shows it).

## Acceptance criteria
- [ ] Width: the content uses a maximum width that suits each page type (tables can be wider than forms), and the layout changes arrangement between phone, tablet, desktop and ultrawide. Measured at 390, 640, 1024, 1440, 1920 and 2560 px (add the last two to the review skill).
- [ ] No flash: the cause is shown with evidence (for example network and paint traces); theme is set before first paint; tab switches show no theme change and no layout jump. Checked on first load, on tab switch, in Light, Dark and System.
- [ ] Access log detail in a dialog that follows the dialog rules of `dashboard-ui` (focus trap, Escape, focus returns to the row, keyboard reachable), with its own URL; the live view and the filters are kept while it is open and after it closes.
- [ ] `dashboard-ui` gets the new rules (width per page type, no theme flash, row detail in a dialog) and `dashboard-ui-review` the new widths and the flash check, in the same change.
- [ ] Handler tests; UI review evidence; gate green.

## Notes
If the navigation fix needs a change in how the dashboard loads pages (for example partial updates with Datastar instead of full page loads), write a proposal first; a fix of the theme timing alone needs none.

## Log

## Follow-ups

## Result
