# 0057: Icons that help the operator, and the date filters of the access log

- status: open
- agent: -
- branch: issue/0057-icons-date-filters
- depends-on: 0056
- touches: internal/web (components, templates, log filters, assets/dashboard.css, styles), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard)
- docs: internal/web/components/README.md

## Goal
Developer review of 0056, the last frontend step before the work goes back to features, sync, API and MCP.

1. Icons. 0056 changed only the icons that existed. The developer wants icons used where they help the operator understand the interface: for example inputs with an icon inside the field (search, filters, IDs, secrets), and other places such as actions, states and empty states. Use the Solar Linear set (D0061).
2. The access log filter "Custom" period. The From and To fields are the browser's native date-time input: it does not follow the dashboard design, its popup is the browser's own, and each field is far wider than its content, so the filter area has much empty space (screenshot of the developer: two fields each about half the page wide). Use the calendar of DatastarUI (`.refs/datastarui/components/calendar`, `datepicker`, `dateinput`), with the time, in the dashboard design. Use the space better: for example, when Custom opens, "Clear filters" may move to the row of the dates. Find the layout that has no wasted space at every width.

## Acceptance criteria
- [ ] Phase 1: a short list in the issue log of where icons go and why (each place: icon, meaning, label kept or not), and the layout of the filter area with Custom open at 390, 1024 and 1440 px (screenshots of a prototype). Send it to the coordinator and wait for the answer before phase 2.
- [ ] Icons in fields are part of the shared input component, not repeated markup. Decorative icons are `aria-hidden`; an icon never replaces a visible label where the meaning is not obvious.
- [ ] From and To use a DatastarUI calendar adapted to this module (record the changes in `components/README.md` as for the other components), with date and time, times in UTC as the page says, keyboard use, and a plain field that works without JavaScript. The server still validates the values (one validation, no duplicate rules). Datastar is the only JavaScript (D0060); the CSP stays as it is (no inline styles or scripts).
- [ ] The filter area has no large empty space with Custom open or closed, from 320 to 2560 px; no control covers text; filter changes keep in-place navigation (D0059).
- [ ] Rules for field icons and the date picker are in `.agents/skills/dashboard-ui/SKILL.md`.
- [ ] Review evidence from `dashboard-ui-review` (320 to 2560 px, light and dark, keyboard, no-script). Gate and integration green.
