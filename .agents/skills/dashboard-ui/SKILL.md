---
name: dashboard-ui
description: Rules for any change to the Gateway dashboard (internal/web, templ, Tailwind, DatastarUI components, assets). Read before you add or change a page, component, style, copy or client script. Pair with dashboard-ui-review before you report done.
---

# Dashboard UI rules

The dashboard is an **Operate** surface: an operator comes to finish a task. Familiar, precise and quiet beats expressive. The tool disappears into the task. Lessons from issue 0019 (three review rounds and the developer's own inspection) are written here so that new work starts at the finished bar.

The bar: good UX, visually pleasant, direct, simple, clean, aligned, consistent spacing, no redundant elements, little text, complete for its scope, not saturated or heavy.

## Stack (D0045)

- templ + Tailwind v4 + Datastar. Components come from DatastarUI (`.refs/datastarui`, pinned in `.refs/REFERENCES.md`), adapted in `internal/web/components` (see its README). Before you write a component, look for it there and copy it. Never hand-roll a look the library already has.
- Colors come only from the theme tokens in `internal/web/styles/theme.css` (`background`, `card`, `foreground`, `muted-foreground`, `primary`, `destructive`, `success`, `border`, `input`, `ring`, …). No new hex values, no invented palette.
- Type: one sans (the system UI stack). Monospace only for IDs, slugs and code. No serif or display font. A new font file is a decision for the coordinator.
- CSP is `'self'`: no inline `<script>`, no `style=""`, no inline event handlers. Behavior is a Datastar attribute that Go and templ render (see JavaScript).
- Run `scripts/generate` after templ or CSS changes; the gate checks that generated files are current.

## Simplicity first (developer rule)

The stack (Go, templ, Datastar) is for simple, efficient and robust code and interface. Take the simplest solution that meets the goal, in this order: semantic HTML and CSS; a native element (`<dialog>`, `<details>`, links, forms); a Datastar attribute or a server-sent patch. No client-side framework, no custom script layer, no complex client state. Fewer moving parts wins over a clever solution.

## JavaScript (D0060)

Datastar is the only JavaScript of the dashboard. Behaviour is a Datastar attribute or action that Go and templ write, or plain HTML and CSS. We write no JavaScript file and no inline script.

- A `data-on:*` attribute holds plain JavaScript. Its names `el`, `evt` and `$` are taken, so declare others (`const d = evt.detail`). Keep one expression in one Go constant or function (`navigate.go`), not copied into templates. A long expression is a sign that the server should send the result.
- A Datastar action that changes state is written with `post` (`forms.go`), which adds `retry: 'never'`, so a lost connection cannot repeat a create or a change. `TestStateChangingActionsNeverRetry` fails on any other `@post`, `@put`, `@patch` or `@delete`.
- A script exception needs coordinator approval and a reason that Datastar, HTML and CSS cannot cover. Record it here.

## Old devices (good practice)

The dashboard should stay usable on old browsers (for example an old iPad), without the same looks. Build the function with HTML first (links with `href`, forms with `method` and `action`, content that the server renders), then add newer features on top, so that a browser without them loses polish and not the task. Improve this where you touch a page; it does not block a change.

## Layout and spacing

- One spacing scale, defined in `internal/web/components/layout.go` (`Gutter`, `Column`, `Section`, `Field`, `Action`, `ActionRow`, `Hint`, `Problem`). Use these constants; do not add one-off padding, gaps or widths. Add a constant when a role is new.
- One grid: header and content share `Column` and `Gutter`. Brand left edge = content left edge; last header control right edge = right edge of a list.
- Width per page type: a list (every main tab) takes the whole `Column`, 1440 px at most, never the full width of an ultrawide screen. A page that is one form takes `FormPage` (768 px). A long form with choices side by side (the permission editor) takes `WideFormPage` (1024 px). Every block narrower than the column is centred in it, under the centred tabs; nothing narrow starts at the left edge (developer, 2026-11-28). A dialog and the sign-in card are narrow. The column is the same on every tab, so nothing moves when the operator switches.
- A wider screen changes the arrangement, not the size of things: stacked rows become columns (`lg:` or `xl:`, when every column fits), filters share one row, two tables sit side by side. Keep running text short (a hint or a sentence, not a line across the screen).
- Use the width for the content. On a wide screen, no block leaves most of the row empty: a narrow label column next to tall stacked blocks, or a few values spread far apart, is a defect. One object is one row, and its facts are columns of that row. Look at the full page at 1920 and 2560 px before you report.
- Show first what the operator must know at a glance; keep the rest one click away. A list row has the name, one status and at most one or two facts. Records, times, explanations and actions go in the dialog of the row (see Row detail). A page that repeats the same facts for every object (a grid of accounts by resources) buries the one that matters.
- Do not show a value that the status already says (an "Initial load: Done" beside "Current"). A healthy row stays quiet: no sentence only to fill a column.
- Stacked action buttons use `Action`: same width, one shared right edge, a clean column.
- Breakpoints change arrangement only (stack vs. row, columns). Sizes stay fixed across breakpoints: control height, header height, page padding. A value like `py-6 sm:py-8` or `h-11 sm:h-10` makes things jump when the window crosses 640 px; do not write it. The maximum widths above are the exception by page type, never by breakpoint.
- Use horizontal space. Two short blocks that fit on one line sit side by side, also at 390 px (for example two token dates, a field and its button). Stack only when the content does not fit.
- The row of main tabs is centred in the column (developer, 2026-11-28).
- Main tabs stay on one row. Use the width inside the navigation container to switch to a native disclosure when the tabs do not fit. Its summary names the current page and its links work with the keyboard, without scripts, and with in-place navigation.
- A line that marks the current entry (the main tabs) is straight from end to end: the element that draws it with a border has square corners on that side (`rounded-t-sm`, never `rounded-sm`). A corner radius bends the ends of a border. Check it in both themes at a large zoom.
- One card per screen section, divided by `Separated` rules. No nested cards, no grid of identical cards as the page structure.
- No horizontal scroll at 390 px. Long names wrap; nothing truncates text the operator needs.

## Controls

- Height 40 px for every input, button, select trigger and theme control, at every width (`components.controlHeight`, `components.IconControl`). Controls in one row have the same height. The developer found 44 px too big (0044); do not make controls larger again, and do not add padding to a button beyond its size.
- Apply transitions only to visual feedback such as colors, opacity and shadows, and respect `prefers-reduced-motion`. Width, position and other layout properties change immediately on resize.
- Use Solar Linear icons from `components/solar` (D0061). Copy only used SVGs from the pinned source. Keep the attribution in the package and in the dashboard credits. Hide decorative icons from assistive technology and name icon-only controls.
- Use `components.Input` for an icon inside a field. Give the icon its own space and keep the label. Use the same treatment for search, identifiers and protected values. A field control such as the calendar trigger must have an accessible name and work with the keyboard.
- Radius has one logic, not one value. `styles/theme.css` derives four steps from `--radius`, and a part takes the step of its role: `rounded-sm` for a small part (badge, checkbox, code chip, a choice inside a group, the focus ring of a text link, the top corners of a tab), `rounded-md` for a control, `rounded-lg` for a block inside a surface (note, notice, code block), `rounded-xl` for a surface (card, dialog), `rounded-full` for a round thing (dot, progress bar). A part inside another takes a smaller step than its parent. Never write a radius as a value (`rounded-[5px]`); `radius_test.go` fails on it.
- One primary action per screen section, always in the same place (title row, right side; full-width row under the title on a phone). Never show the same action twice in one state.
- Disabled looks quieter than enabled, in both themes. A button that would do nothing (Rename with an unchanged name) stays disabled.
- A list shows one object a row, in a stable order (by name; logs newest first), with its status as a badge and its ID when two names match. A list that grows with configuration (accounts, credentials) has `listFilter`. Rows stack on a phone and become columns on a wide screen.
- Filters apply on change; one reset control; no Apply button. A select or a checkbox applies when it changes, a typed field after a short pause and on Enter (`applyOnChange`, `applyOnType`). The server patches the list in place and gives the browser its address, so a reload or a copied link shows the same list; paging and a live view follow the filters. The row of filters ends with `filterActions`: one "Clear filters", disabled at the defaults. It sits in the last cell of the filter row, in line with the fields, and never takes a row alone from 640 px up. The form stays a plain GET form, with a submit button inside `<noscript>`. A change in place never moves the focus.
- Use `components.DateTimeInput` for a date and time bound. Show UTC in the label, use the single-month calendar and keep a plain typed field. Done applies the selected date and time as one change. The server validates the submitted range. In the access log, place From and To beside Period when space permits. Clear filters ends the last row and fills its column when both filter rows have the same columns.
- A list that can be long (access log, audit) loads without pages: the filters sit above it, and more rows load as the operator reaches the end (`moreRows` is a link to the next page with `data-on-intersect`; the server answers with `appendRows`). The link still pages without scripts. A live view shows the newest window only.
- Programmatic focus targets (a heading with `tabindex="-1"` that receives focus after navigation) get `outline-none` and no ring. Rings are for elements the user tabs to.

## State and status

- Color has one meaning each (developer, 2026-11-28). Amber says that something needs the operator's action, as a notice: one icon and text (`components.Notice`). Red marks a delete (a granted delete or a destructive action) and a form error. A badge only carries the status of the object that a row, page or dialog is about, one for each object. Counts, names, levels and filters are plain text.
- Each kind of value has one place: facts of the same kind sit in the same column with the same text style and first lines aligned; a list of accounts has its state in its own column; the warnings of one block share one notice, never badges beside a disclosure.

- One status model per object, shown the same way everywhere (row, badge, dialog). Status badges use semantic tones and keep their text (color is never the only signal).
- An event is not a state. A failed attempt shows inside the card as "Last … attempt failed · <time>" with the reason and the next step; it never replaces or contradicts the badge.
- No dead ends. Every error state offers its recovery on the same screen (edit credentials, retry, delete a never-used item). A reversible action has its reverse (Disable ↔ Enable).
- Destructive actions confirm in a dialog that uses the display name (never the slug), says the consequence, and says what is kept only when it exists.
- Empty states say what is missing and give the one next action.
- 404 and error pages use the layout, keep the signed-in header, and link back.

## Forms

- Persistent labels. Placeholders start with "e.g." so they never look like values.
- Use `novalidate`. Validate on the server before writing. Show all field errors in form order with `aria-invalid` and focus the first invalid field.
- For a rejected Datastar submit, patch notes and update ARIA and focus on the existing inputs. This keeps typed values, including secrets. A plain POST restores non-secret values on the full page and tells the operator when to type a secret again.
- A stored secret is optional on edit: "A secret is stored. Type a new one to replace it."
- Cancel returns to where the operator came from. Warn before leaving a changed form. Hide navigation that points to the current page.
- An empty sign-in submit says "Enter your username and password." and makes no login attempt.

## Feedback

- Success: a one-time toast with the object's display name. Never a query parameter that comes back on reload.
- Errors stay inline, next to what failed. No toast that repeats an inline error.
- Toasts sit bottom-right on desktop and in the page flow on a phone. They never cover the header or a control and sit below dialogs.

## Navigation (D0059)

The signed-in dashboard changes in place, and every address stays a page of its own.

- One page is one template through `layout`. `render` answers a navigation with the title, the main tabs and the content (`#page`) of that same template. Never write a second template for a page that changes in place.
- A link is a plain `<a href>`; the click handler of the body (`clickLink`) shows its page in place. Do not add a click action to navigate. Modifier keys, new tabs, reloads and use without scripts get the full page.
- A form of a signed-in page keeps its `method` and `action` and sends through Datastar (`postForm`, `dialogPost`). Its handler ends with `goTo`, never `http.Redirect`: a redirect loads a new document. Sign-in and Sign out are documents.
- The same path again is a refresh: the content is morphed, so the scroll position and an open dialog stay, and the body of that dialog starts anew. Another path replaces the content, starts at the top (Back restores the position) and moves the focus to the `h1`. Every page has one `h1` with `tabindex="-1"`.
- The title follows what the operator sees: `page.title`, also for the dialog of a row.
- Content arrives after the load, so behaviour sits on the body or is a Datastar attribute of the content (`data-init`), never in a script that ran at the load.
- No dead end and no silence: a navigation without an answer loads the address as a document, and a failed action opens the `problem` dialog. A changed form (`data-dirty`) asks before the page goes. The body counts the requests of each element and tells a request that ended without any answer (`answers`).
- An ended session leads to the sign-in page and then back to the page (`signInFirst`). Only a path of this dashboard passes `returnPath`.
- The only motion between pages is one 120 ms fade of the view transition, and none with `prefers-reduced-motion`. The header and the tabs are equal in both pages, so they do not move.

## Row detail

Every list opens the detail of a row in a dialog over the list (`showDetail`, `rowLink`, `detailLink`). The operator keeps the list, its filters, its scroll position and a live view.

- The row is a real link to the address of the detail. Without scripts, with a modifier key or from a bookmark, that address shows the list with the dialog.
- While the dialog is open, the address bar holds the address of the detail; closing restores the list's address. Use `history.replaceState`; do not manage a history stack.
- A change inside the dialog ends on the address of the object, with the notice inside the dialog.
- A detail that leads to an editor (credential, permission editor) shows the editor in the same dialog at the same size (`openInDialog`, `components.WideDialog`). Save and Cancel return to the detail with the saved state, and a confirmation opens above it (D0059). A dialog with a changed form asks before it closes or leaves the form (`data-warn-unsaved`, `data-leaves`). The address of the editor is still a page of its own, for a direct link and without scripts.
- Open Add account and Add credential in the detail dialog from their lists. Cancel returns to the source list. Success shows the new account or the token in the dialog. Each Add address also serves a full page.

## Dialogs

Use `components.Dialog` only to protect a decision (destructive action) or a short focused edit, and `showDetail` for a row. Both are the native `<dialog>` shown with `showModal`, which makes the page inert, keeps focus inside, closes on Escape and returns focus to the trigger. Do not write a script for what the element does. A destructive dialog puts `autofocus` on Cancel; Cancel runs `components.DialogClose`. `styles/theme.css` locks the page scroll.

- Keep at least `1rem` between a modal and each window edge, from 320 px wide and in short windows. The dialog scrolls inside this margin.
- A changed form uses the shared “Discard changes?” modal for in-dashboard navigation and dismissal. Put the first focus on “Keep editing”. Keep the native warning for a real page unload.

## Themes

Light, Dark and System (default). The choice persists, applies on every page including sign-in, and never flashes the wrong theme on a first load or a change of page. Every new element is checked in both palettes.

- The first byte carries the theme: the server reads the `gateway_theme` cookie and renders `data-theme` on `<html>`, `<meta name="color-scheme">` and the pressed theme button. No script takes part in the first paint.
- System is CSS (`prefers-color-scheme` in the `dark` variant of `styles/theme.css`), so it follows the device live and works without JavaScript. Do not toggle a theme class from a script. Define each token once, in the `:root` block.
- Use a Datastar click to save and apply the signed-in theme choice. Strict-CSP views with a theme control use a CSRF-protected native POST.
- Nothing may repaint after load: render the initial state (pressed, hidden, selected) on the server, not from a script.
- Address assets with `assetURL`. Its content hash lets the browser keep them, so a change of page waits for the page alone. Pages stay `no-store`.

## Copy

- Short, plain, sentence case. Say each idea once; if the heading says it, delete the intro.
- Controls name their action ("Reauthorize in Olist", "Edit credentials"). Errors name the problem and the recovery.
- Operator words, not implementation words: "characters", not "bytes"; display names, not slugs; no internal codes as the message.
- A thing has one name. A replica resource takes `Label` of `replica.Resource`; never show a table or column name, and add no second list of labels in a page.
- Relative times first ("expires in 3 h"), exact UTC in `title`. Every timestamp uses `components.Time`: absolute values use the viewer's locale and time zone on a 24-hour clock, with labeled UTC as the no-script fallback. Relative values and durations keep their form.

## Accessibility

- Contrast: text and badge text ≥ 4.5:1, large text and control borders ≥ 3:1, in both themes.
- Visible focus on every tabbable element. Logical tab order that matches the visual order.
- Accessible names on icon-only controls. Live regions (`role="status"`, `aria-live`) for toasts.

## Security (do not trade for looks)

CSRF on every non-GET form, `http.CrossOriginProtection` on the web mux, escaped output only (no `templ.Raw` with data), secrets never rendered back, no secrets or form values in logs. See D0042, D0045.
