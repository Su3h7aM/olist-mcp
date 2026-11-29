# 0053: The dashboard navigates in place, like one application

- status: done
- agent: agent-4
- branch: issue/0053-in-place-navigation
- depends-on: 0049
- touches: internal/web (layout, handlers, all page templates, assets), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard)
- docs: -

## Goal
D0059. Developer: every tab or menu change feels like the browser reloads and enters a new page. Everything must feel like one application, one interface, while it stays server-rendered with Datastar and Go (D0045).

## Acceptance criteria
- [x] Tabs, menus and in-app links load the new content in place through Datastar: only the changing region is patched; header and tabs do not repaint; the URL, title, Back and Forward, and focus follow the content.
- [x] Each URL still answers a full page for a direct link, reload, new tab, Ctrl-click and use without JavaScript. One template per page renders both the full page and the fragment.
- [x] Session expiry, a server error and a redirect during an in-place request behave correctly (for example, an expired session leads to the sign-in page, then back).
- [x] Short calm transitions, no blank or unstyled flash, no layout shift, `prefers-reduced-motion` respected; theme never flashes.
- [x] The rules are in `.agents/skills/dashboard-ui/SKILL.md`.
- [x] Review evidence from `dashboard-ui-review` (including a recording or frame capture of a tab change). Gate and integration green.

## Notes
- Start after 0049 is merged; 0049 already moves the credential editor into the credential dialog (D0059, stacked dialogs).
- Use what Datastar and its Go SDK provide (`xerj code dashboard-ui "<words>"`); no client-side router.

## Log

### 2026-11-29 (agent-4)
- Sources: XERJ memory recall; XERJ corpus `dashboard-ui` (`datastar-go/datastar/elements.go:94`, `PatchElements` with view transitions, commit `60dc10ebdaad`); the bundle `internal/web/assets/datastar.js` for fetch events, cancellation and morph.
- Datastar facts that shape the design: an answer that is not 200 raises only the `error` event; with `retry: 'never'` a network error raises only `finished`; `ExecuteScript` and `ReplaceURL` need an inline script, which the CSP blocks.
- Design: `layout` writes the document, or only the title and main tabs, the content (`#page`) or the dialog body. `render` selects by the `X-Dashboard-Nav` header. The body of a signed-in page owns links, history, scroll, focus and the fallback to a document load as Datastar expressions that Go renders (`navigate.go`). There is no client-side router and no script of our own (D0060; the first version had `assets/nav.js`, and the developer asked to remove it).
- Found in the browser and fixed: a refresh kept the disabled state and the closed notice of the open dialog (the dialog body is now replaced); focus fell to the page after a save; the title did not follow the dialog of a row; the view transition took 250 ms because only the old and new images were set to 120 ms; a missing page that the browser loaded did not navigate in place; `returnPath` let `..` leave the dashboard path on the same host.
- D0060: `nav.js` and the global of `form.js` are gone. Each request counts as started, answered and finished on its own element, so a request that ended with no answer is a failure, also with `retry: 'never'`, which raises no event for a lost network. `post` in `forms.go` is the only way to write `@post`, and `TestStateChangingActionsNeverRetry` checks it.
- Preview commit sent to the coordinator before the review.

### Review (`dashboard-ui-review`, Chromium, demo on 8817)
Scripts and output are in `.agents/scratch/0053/review/` (`nav`, `frames`, `flows`, `centre`, `authorize`).
- Tab changes, 150 ms latency, light and dark, 1280 px: 67 frames each, no blank or other-theme frame, 0 header pixels differ between frames (scrollbar column excluded), no `layout-shift` entry, header and content at the same place on long and short pages. Contact sheets: `tabchange-light.png`, `tabchange-dark.png`; frames: `frames-light/`, `frames-dark/`.
- Motion: 120 ms view transition; no animation with `prefers-reduced-motion: reduce`.
- No document load during in-place navigation, forms and dialogs. A newer navigation ends the earlier one; leaving the access log ends the live stream.
- Focus, title, address, Back and Forward and scroll follow the content. Keyboard: Enter on a tab focuses the `h1`; Escape in a row dialog returns focus to the row. Ctrl-click opens a full page in a new tab.
- Content that arrives in place: list filter, form validation, unsaved guard, token copy, infinite scroll and appended row dialog work. Back does not show a created token again.
- Failures: a server error on navigation loads the address as a document; a failed action opens the `problem` dialog; an ended session leads to sign-in and back, from a tab and from a form in a dialog.
- Authorization in the fake Olist, accept and deny, then navigation in place.
- Without JavaScript: tabs, row page, rename, sign-in and return work.
- Widths 390, 639, 640, 1024, 1440, 1920, 2560: no horizontal scroll on the lists, the add forms, the editor and two dialogs. Add account, Add credential and the editor are centred (offset 0 at 1440 and 2560).
- Contrast of the `problem` dialog (title, text, Reload): light 17.41, 6.12, 7.86; dark 14.63, 6.43, 6.60.
- Console: only the 400, 401, 404 and 500 answers that the checks cause.
- A lost connection: a navigation makes one request, then the browser loads the address; a form post makes one request and opens the `problem` dialog (`netfail.mjs`).
- Not checked again: first load with `dashboard.css` blocked (the theme still comes from the server), dialog focus trap and backdrop click (not changed). Not checked: Firefox, Safari and old browsers; a network failure that returns after the first answer of a stream.

## Follow-ups
- A save in a dialog resets values that are typed but not saved in the other forms of that dialog. A full page load did the same before. Keeping them needs a decision on which controls a refresh keeps.
- Assessment of the older scripts for the issue of D0060 (the coordinator opens it):
  - `copy.js` (20 lines): a `data-on:click` expression with `navigator.clipboard.writeText` and a `data-text` signal for the status line. No exception needed.
  - `theme.js` (19 lines): a `data-on:click` on each theme button that writes the cookie and `data-theme`, with `aria-pressed` from a signal. The server already renders the saved choice and CSS follows the system, so no first-paint exception is needed. A form that posts the choice would make it work without JavaScript too.
  - `form.js` (about 90 lines): the validation needs signals for each field and its note; the server already checks the same rules and shows the form again with the error (`finishForm`). Decision needed: keep the client check, or drop it for one round trip. The guard for changed forms (`data-dirty`, `data-leaves`, `cancel`) can be `data-on:*` expressions as the body does for navigation.
- At 390 px with a classic scrollbar (desktop emulation), the last main tab wraps to a second row. Not changed here.

## Result
Landed in three changes: in-place navigation, return to the page after sign-in, and centred one-form pages. No script of our own was added (D0060).

- Use: nothing to configure. Signed-in pages change in place; every address still answers a full page, also without JavaScript.
- Rules for new pages: section "Navigation (D0059)" in `.agents/skills/dashboard-ui/SKILL.md`.
- Known gaps: see the follow-ups and the checks that were not done.
