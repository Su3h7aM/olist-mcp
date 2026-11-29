# 0056: Finish the dashboard design: icons, small screens, resize

- status: open
- agent: -
- branch: issue/0056-dashboard-finish
- depends-on: 0054
- touches: internal/web (components, layout, templates, assets/dashboard.css), .agents/skills/dashboard-ui, .refs/REFERENCES.md, tests/dashboarddemo
- docs: internal/web/components/README.md, internal/web/assets/README.md

## Goal
Developer: the last details to close the frontend and design stage.

1. Use the Solar icon set (https://solar-icons.dev/) for the dashboard icons (D0061).
2. On small screens, dialogs touch the edges of the screen. They must keep a margin to the screen edges.
3. On phones and small windows, the main tabs must become a menu, not wrap to a second row.
4. When the window changes size, some buttons move to their new layout with an animation and pass over text during it. No control may cover text, at any width or during any change of width.

## Acceptance criteria
- [ ] Every icon in the dashboard is a Solar icon, in one style, vendored as D0061 says (pinned source, attribution, accessible names). No new JavaScript (D0060).
- [ ] Dialogs keep a visible margin to all screen edges from 320 px up, also in short windows; their content scrolls inside the dialog, not the page.
- [ ] Below the width where the tabs do not fit on one row, the tabs are a menu that works with keyboard and without JavaScript, shows the current page, and keeps in-place navigation (D0059). No wrap at any width, with overlay and classic scrollbars.
- [ ] Find every layout change that animates on resize, and remove the overlap: no control covers text before, during or after a change of width. Respect `prefers-reduced-motion`.
- [ ] Rules for icons, dialog margins, the tab menu and resize behaviour are in `.agents/skills/dashboard-ui/SKILL.md`.
- [ ] Review evidence from `dashboard-ui-review`: 320, 390, 639, 640, 1024, 1440, 1920, 2560 px, light and dark, keyboard, no-script; frames captured during a slow window resize that show no overlap. Gate and integration green.

## Notes
- Find the cause of the overlap before you fix it (which elements, which transition). Do not hide it with a delay.
- Send the coordinator a preview commit when the four points work, before the full review.

## Log

## Follow-ups

## Result
