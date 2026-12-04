---
name: dashboard-ui-review
description: Live browser verification checklist for Gateway dashboard (`internal/web`) changes.
---

# Dashboard UI review

Static tests do not catch visual defects. Before finalizing a significant dashboard UI change, run the live demo and inspect rendered screenshots in Light and Dark themes.

## Live demo

```sh
GATEWAY_DEMO_PORT=8811 scripts/dashboard-demo
```

- Use a dedicated port per session and stop the demo when finished (remove only `olist-dashboard-demo-postgres-<port>` if cleaning up).
- Seed any new state or surface in `tests/dashboarddemo/fixture` so it is reachable.

## Visual & behavioral checks

1. **Viewports & themes:** Check phone (`390px`) and desktop (`1280px`–`1440px`, plus `1920px` for dense lists) in both Light and Dark themes. Inspect captured PNGs directly for clipping, detached popovers, awkward wrapping, dead whitespace, or broken hierarchy.
2. **Interactive flows:** Test default, filtered, empty, error, open dialog/popover, and pagination states. Verify URL sync, reload persistence, and JavaScript-disabled fallback.
3. **Keyboard & focus:** Verify logical Tab order, visible focus rings, dialog focus trap + Escape close + focus return, and accessible names on icon-only controls.
4. **Console & copy:** Confirm zero unexpected console/CSP errors and concise, non-jargon operator copy.
