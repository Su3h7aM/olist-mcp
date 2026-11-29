# 0053: The dashboard navigates in place, like one application

- status: in-progress
- agent: agent-4
- branch: issue/0053-in-place-navigation
- depends-on: 0049
- touches: internal/web (layout, handlers, all page templates, assets), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard)
- docs: -

## Goal
D0059. Developer: every tab or menu change feels like the browser reloads and enters a new page. Everything must feel like one application, one interface, while it stays server-rendered with Datastar and Go (D0045).

## Acceptance criteria
- [ ] Tabs, menus and in-app links load the new content in place through Datastar: only the changing region is patched; header and tabs do not repaint; the URL, title, Back and Forward, and focus follow the content.
- [ ] Each URL still answers a full page for a direct link, reload, new tab, Ctrl-click and use without JavaScript. One template per page renders both the full page and the fragment.
- [ ] Session expiry, a server error and a redirect during an in-place request behave correctly (for example, an expired session leads to the sign-in page, then back).
- [ ] Short calm transitions, no blank or unstyled flash, no layout shift, `prefers-reduced-motion` respected; theme never flashes.
- [ ] The rules are in `.agents/skills/dashboard-ui/SKILL.md`.
- [ ] Review evidence from `dashboard-ui-review` (including a recording or frame capture of a tab change). Gate and integration green.

## Notes
- Start after 0049 is merged; 0049 already moves the credential editor into the credential dialog (D0059, stacked dialogs).
- Use what Datastar and its Go SDK provide (`xerj code dashboard-ui "<words>"`); no client-side router.

## Log

## Follow-ups

## Result
