# 0057: Icons that help the operator, and the date filters of the access log

- status: in-progress
- agent: agent-3
- branch: issue/0057-icons-date-filters
- depends-on: 0056
- touches: internal/web (components, templates, log filters, assets/dashboard.css, styles), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard)
- docs: internal/web/components/README.md

## Goal
Developer review of 0056, the last frontend step before the work goes back to features, sync, API and MCP.

1. Icons. 0056 changed only the icons that existed. The developer wants icons used where they help the operator understand the interface: for example inputs with an icon inside the field (search, filters, IDs, secrets), and other places such as actions, states and empty states. Use the Solar Linear set (D0061).
2. The access log filter "Custom" period. The From and To fields are the browser's native date-time input: it does not follow the dashboard design, its popup is the browser's own, and each field is far wider than its content, so the filter area has much empty space (screenshot of the developer: two fields each about half the page wide). Use the calendar of DatastarUI (`.refs/datastarui/components/calendar`, `datepicker`, `dateinput`), with the time, in the dashboard design. Use the space better: for example, when Custom opens, "Clear filters" may move to the row of the dates. Find the layout that has no wasted space at every width.

## Acceptance criteria
- [x] Phase 1: a short list in the issue log of where icons go and why (each place: icon, meaning, label kept or not), and the layout of the filter area with Custom open at 390, 1024 and 1440 px (screenshots of a prototype). Send it to the coordinator and wait for the answer before phase 2.
- [ ] Icons in fields are part of the shared input component, not repeated markup. Decorative icons are `aria-hidden`; an icon never replaces a visible label where the meaning is not obvious.
- [ ] From and To use a DatastarUI calendar adapted to this module (record the changes in `components/README.md` as for the other components), with date and time, times in UTC as the page says, keyboard use, and a plain field that works without JavaScript. The server still validates the values (one validation, no duplicate rules). Datastar is the only JavaScript (D0060); the CSP stays as it is (no inline styles or scripts).
- [ ] The filter area has no large empty space with Custom open or closed, from 320 to 2560 px; no control covers text; filter changes keep in-place navigation (D0059).
- [ ] Rules for field icons and the date picker are in `.agents/skills/dashboard-ui/SKILL.md`.
- [ ] Review evidence from `dashboard-ui-review` (320 to 2560 px, light and dark, keyboard, no-script). Gate and integration green.

## Log

### Phase 1 prototype

| Place | Solar Linear icon | Meaning | Label |
| --- | --- | --- | --- |
| Account, credential and sync list search fields | Magnifier | Find a row by text | Keep the field name and accessible label. |
| Sign-in username | User | Operator identity | Keep “Username”. |
| Account client ID and slug | User ID | Account identifiers | Keep “Client ID” and “Slug”. |
| Sign-in password and account client secret | Lock Keyhole | Protected value | Keep the field labels and the “Show” or “Hide” action where present. |
| From and To | Calendar | Open the date and time picker | Keep “From (UTC)” and “To (UTC)”. Name each icon button for its field. |
| Calendar month controls | Alt Arrow Right, rotated for Previous | Change the displayed month | Use accessible names “Previous month” and “Next month”. |
| Clear filters | Restart | Restore the default filters | Keep “Clear filters”. |
| Start and stop live view | Play and Stop | Start or stop the request stream | Keep both action labels and the live status text. |
| Copy token | Copy | Copy the token to the clipboard | Keep “Copy token”. |
| Access log and audit empty states | Clipboard List | No request or action records | Keep the empty-state message. |
| List filter with no matches | Magnifier | No row matches the filter | Keep the empty-state message. |

- Keep the log selects clear for their values and dropdown arrows. Use one input treatment for icons. An icon inside the input must have its own space so it cannot cover text.
- Put both UTC dates in the main filter row on a wide screen. At 1024 px, put Period, From, To and Clear filters on the second row. At 390 px, use two columns for the dates and put Clear filters below them. At 320 px, stack the dates. When the calendar is open, use one month and a 24-hour UTC time field. “Done” confirms the picker value and applies that filter change once.
- Dark prototype with Custom and the From calendar open at [390 px](../../scratch/0057/custom-390.png), [1024 px](../../scratch/0057/custom-1024.png) and [1440 px](../../scratch/0057/custom-1440.png). [390 px with the calendar closed](../../scratch/0057/custom-390-fields.png) shows the position of Clear filters.
- Chromium measured 40 px control heights and date widths of 149, 226 and 154 px at the three requested widths. It found no horizontal overflow at the nine widths in the [measurement report](../../scratch/0057/prototype-report.json). This is a static prototype with the dashboard CSS and fictional rows. Keyboard behavior, server validation and light mode are phase 2 checks.
- Adapt the single-month grid and navigation from `dashboard-ui datastarui/components/calendar/calendar.templ:205`, the trigger and panel from `datastarui/components/datepicker/datepicker.templ:60` and `:379`, and the typed entry pattern from `datastarui/components/dateinput/dateinput.templ:30` (`feb9af0c58ade31f8fefc1443b7e7e15ad413242`). Keep one editable field per bound and let the server validate both bounds.
- The coordinator approved phase 1. The developer asked for Clear filters to fill the last column at 1024 px. The implementation aligns it with the Status select above it.

### Unsaved changes

- The developer also reported the browser confirmation after Cancel in the credential permission editor. It comes from `internal/web/navigate.go`. Use the dashboard modal shared by Disable and Revoke as the model for “Discard changes?”. “Keep editing” keeps the values and returns focus to the control that opened the confirmation. “Discard changes” continues the original in-dashboard action. Check Cancel, Close, Escape and backdrop dismissal in the editor.
