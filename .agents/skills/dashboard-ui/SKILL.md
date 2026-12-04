---
name: dashboard-ui
description: Domain UX, layout, component, and navigation rules for Gateway dashboard changes (`internal/web`). Pair with `dashboard-ui-review`.
---

# Dashboard UI rules

The dashboard is an **Operate** surface: familiar, precise, quiet, and direct. Static CSP/token/radius/JS/time policies are enforced by `internal/web/*_test.go`; this file covers UX and structural conventions.

## Simplicity & stack

- Prefer the simplest mechanism in order: semantic HTML + CSS -> native elements (`<dialog>`, `<details>`, `<a href>`, `<form method action>`) -> Datastar attribute or server-sent SSE patch.
- Reuse DatastarUI adaptations in `internal/web/components` before writing custom markup. Use `components.layout` spacing constants (`Gutter`, `Column`, `Section`, `Field`, `Action`, `ActionRow`, `Hint`, `Problem`).
- Build every link and form to work without JavaScript first (plain `href`, plain GET/POST fallback with `<noscript>` submit where filters auto-apply), then enhance in place with Datastar.
- Keep reusable `data-on:*` expressions in shared Go helpers (`navigate.go`, `detail.go`, `filters.go`), never duplicated across templates. Never shadow `el`, `evt`, or `$`.

## Layout & density

- Keep page widths consistent by page type: main lists use `Column` (max 1440 px), single forms use `FormPage` (768 px), side-by-side permission forms use `WideFormPage` (1024 px). Center narrower blocks.
- One object per list row with name, one status badge, and at most one or two key facts; keep details and secondary actions in the row detail dialog (`showDetail`, `rowLink`, `detailLink`).
- Do not repeat values the status already implies. Healthy rows stay quiet.
- One card per section divided by `components.Separated` (no nested cards or redundant card grids).
- No horizontal scroll at 390 px; let long names wrap. Put short pairs side by side when they fit.

## Filters, pagination, and forms

- Filters live in a plain GET form with persistent `<label>`s. Selects/checkboxes apply immediately (`applyOnChange`), typed fields debounce + apply on Enter (`applyOnType`), patching results in place and syncing the URL via `history.replaceState` without moving focus (except Clear filters focusing the first field).
- End filter rows with `filterActions`: one "Clear filters" control disabled at defaults, plus a `<noscript>` submit button.
- Long lists paginate with `moreRows` (`data-on-intersect`) + `appendRows`, preserving active filters in pagination links.
- Forms use `novalidate`, validate server-side before writing, show all errors inline in form order with `aria-invalid`, focus the first invalid field, and preserve typed values on Datastar rejection.
- Destructive confirmations use `components.Dialog` showing the display name (not slug), consequence, and `autofocus` on Cancel. Unsaved forms warn via the shared discard dialog.

## Copy, status & accessibility

- Short, plain sentence case. Operator words (display names, "characters", `replica.Resource` labels), never internal table names or raw codes.
- Color meanings: amber notice (`components.Notice`) for operator action needed; red for destructive actions and form errors; badges carry object status with text (never color alone).
- One-time success toasts (`setNotice`) carry the display name; errors stay inline (never duplicate an inline error in a toast).
- Contrast >= 4.5:1 for text/badges and >= 3:1 for control borders in both Light and Dark themes. Visible focus on tabbable elements; accessible names on icon-only controls; `role="status"` on empty states.
- Run `scripts/generate` after editing `.templ` or CSS files.
