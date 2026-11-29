# 0056: Finish the dashboard design: icons, small screens, resize

- status: done
- agent: agent-3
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
- [x] Every icon in the dashboard is a Solar icon, in one style, vendored as D0061 says (pinned source, attribution, accessible names). No new JavaScript (D0060).
- [x] Dialogs keep a visible margin to all screen edges from 320 px up, also in short windows; their content scrolls inside the dialog, not the page.
- [x] Below the width where the tabs do not fit on one row, the tabs are a menu that works with keyboard and without JavaScript, shows the current page, and keeps in-place navigation (D0059). No wrap at any width, with overlay and classic scrollbars.
- [x] Find every layout change that animates on resize, and remove the overlap: no control covers text before, during or after a change of width. Respect `prefers-reduced-motion`.
- [x] Rules for icons, dialog margins, the tab menu and resize behaviour are in `.agents/skills/dashboard-ui/SKILL.md`.
- [x] Review evidence from `dashboard-ui-review`: 320, 390, 639, 640, 1024, 1440, 1920, 2560 px, light and dark, keyboard, no-script; frames captured during a slow window resize that show no overlap. Gate and integration green.

## Notes
- Find the cause of the overlap before you fix it (which elements, which transition). Do not hide it with a delay.
- Send the coordinator a preview commit when the four points work, before the full review.

## Log

- The coordinator confirmed Solar Linear. Its single-weight outlines match the small controls and stay legible in both themes.
- Chromium showed that `transition-all` on shared buttons and links animated `width` at responsive breakpoints. When an account dialog changed from 630 px to 650 px, the Edit credentials and Disable controls were 553 px wide during the change. Their final width was 160 px. The layout switched to rows as soon as the window crossed the breakpoint.
- The preview at `128c3e73` passed the 320 px smoke test and went to the coordinator. The full review led to an inset focus ring on the navigation summary and a smaller breakpoint with room for all six tabs.

## Follow-ups

- The overlay scrollbar check used a zero-gutter viewport in Chromium. Native overlay scrollbar rendering on other devices remains unverified.

## Result

- The dashboard uses 13 Solar Linear icons, with their source pin and CC BY 4.0 credit. The browser tab uses the same Server Square mark as the header.
- Dialogs keep a `1rem` margin on each edge. At 320 × 320 px, the Add credential dialog scrolled 89 px while the page stayed at 0. A stacked confirmation kept margins of at least 16 px. Escape returned to the detail, and Close returned focus to the list row.
- The menu opens with Enter or Space and names the current page. The six tabs fit in 346 px. The menu switches to tabs at 368 px of navigation space, which took a window width of 415 px with a classic scrollbar or 400 px with zero gutter.
- Buttons change size immediately. Chromium checked 32 frames across the navigation, action row and filter breakpoints. It detected no layout transitions or control overlap in the sampled rows. Reduced motion disabled the control transitions.
- Chromium measured 11 dashboard views at the eight widths in both themes, with 176 passing layout checks. At 1920 px, list, form and wide-form cards measured 1440, 768 and 1024 px. The header matched the column edges. Keyboard navigation, direct links without scripts, theme changes and in-place navigation passed. The matrix had no console errors.
- `mise run gate` and `mise run integration` passed. Local evidence is in `.agents/scratch/0056/report.json`, `interaction-review.json`, `frames/`, `gate.log` and `integration-final.log`.
