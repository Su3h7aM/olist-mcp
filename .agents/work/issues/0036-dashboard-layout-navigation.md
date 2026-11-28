# 0036: Dashboard layout width, navigation without flash, row detail in a dialog

- status: in-progress
- agent: agent-4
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

- 2026-11-28 (agent-4): rebased on `dev` with the coordinator update (every list opens its row detail in a dialog; simplicity rule). The developer also asked: semantic HTML, minimal JavaScript, and a dashboard that stays functional on old devices (progressive enhancement, a good practice and not a strict rule). The advisor was not available (`too_many_requests`).
- Flash, cause (measured on the unchanged dashboard in headless Chromium 158, evidence in `.agents/scratch/0036/before*`): (1) before the stylesheet applied, a page painted `rgb(255,255,255)` in every theme, also dark, because nothing declared a color scheme; (2) every tab switch is a full document load and every response had `Cache-Control: no-store`, so each switch fetched the 9 assets again and the first paint took two round trips (about 1470 ms at 700 ms latency); (3) the theme control painted with no selection and then animated about 700 ms later. Not confirmed: the white frame itself on screen. Headless Chromium keeps the old frame during a navigation; whether the developer's browser drops it was not observed (no virtual display on this machine).
- Flash, fix: theme in a cookie and server-rendered (`data-theme`, `color-scheme` meta, pressed button); System through CSS; `assets/theme.js` reduced to saving a new choice; assets under a content hash with `Cache-Control: private, immutable` (pages and the CDN header stay `no-store`); `scrollbar-gutter: stable`. After: the canvas matches the theme, assets come from the cache, first paint in one round trip (about 760 ms), one state of the theme control. Full page loads stay, so no proposal. A theme that an operator chose before this change was in `localStorage` and returns to System once.
- Row detail: one mechanism for every list. A row is a link to the address of the detail; a Datastar attribute fetches the dialog alone (`showDetail` patches `#detail`), a page load renders the list with the dialog in it. The dialog is the native `<dialog>` with `showModal`; `assets/dialog.js`, `assets/combobox.js`, the combobox component and the switchers are gone (no new script). `history.replaceState` keeps the address; there is no history stack, so Back leaves the list page.
- Lists: access log, accounts (`/`) and credentials (`/credentials`) are lists with detail dialogs; sync (account name) and audit (target name) open the same account or credential dialog over their list. An audit row has no other detail than what the row shows. Usage rows open the filtered log: a change of list, not a row detail. Accounts and credentials keep type-to-filter (the reason for the switcher of 0019) with two Datastar attributes.
- Own views, not dialogs: the permission editor (long form: operation groups, fixed filters, warning about unsaved changes) and the two add forms (not the detail of a row; the new token shows once on its own page).
- A change inside a dialog (rename, revoke, enable) ends on the address of the object, so a change made from the sync or audit list shows the object over its own list.
- Browser check of the dialogs: 72 of 72 (`.agents/scratch/0036/dialog.mjs`, `dialogs/report.json`): click, Enter, Ctrl+click, Escape, Close, backdrop, reload, live view, nested confirmation, forms, filter, JavaScript off. Native modal behavior: Tab never reaches the page behind the dialog, but it passes through the browser's own controls (`document.body` in headless Chromium) and does not cycle inside the dialog as the removed script did.
- Old devices: rows, forms and the dialog work as links and plain HTML without scripts; the confirmations (disable, delete, revoke, remove access, edit credentials) need Datastar, as before.

## Follow-ups

## Result
