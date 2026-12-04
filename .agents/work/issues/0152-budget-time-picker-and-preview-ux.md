---
id: 0152
title: Fix budget TimeInput popover placement and redesign on-demand weekly preview UX
status: open
phase: 4
depends_on: [0151]
touches:
  - internal/web/components/time_input.go
  - internal/web/components/time_input.templ
  - internal/web/components/time_input_templ.go
  - internal/web/components/picker.go
  - internal/web/components/picker.templ
  - internal/web/components/picker_templ.go
  - internal/web/styles/field-picker.css
  - internal/web/styles/budget.css
  - internal/web/budget.go
  - internal/web/budget.templ
  - internal/web/budget_templ.go
  - internal/web/budget_preview.go
  - internal/web/budget_preview.templ
  - internal/web/budget_preview_templ.go
  - internal/web/assets/dashboard.css
  - internal/web/accounts_test.go
  - internal/web/budget_test.go
---

# Fix budget TimeInput popover placement and redesign on-demand weekly preview UX

## Problem

Live testing of the account budget editor (`0150`, `0151`) exposed two severe UI/UX defects that were missed because earlier reviews checked numbers and code without visually inspecting the rendered screenshots:

1. **TimeInput popover renders in the wrong place.** Opening the clock popover on Start/End time fields inside the account dialog places the popover far from its trigger/input (broken positioning, likely caused by CSS anchor positioning / `position: fixed` / top-layer `<dialog>` interaction or missing anchor fallback inside the scrolled dialog).
2. **Weekly preview layout is intrusive and broken.** Rendering the 7-day preview permanently open below the exception rows creates a large, cluttered block with awkward text and empty whitespace inside the account dialog. The developer wants the preview concept kept, but presented **on demand** (for example, a clean button/toggle/disclosure or modal/popover that the operator clicks to show the preview) and visually redesigned so that when opened it is compact, well-aligned, and pleasant to read.

## Scope

- Inspect the live rendered account dialog and budget editor in a real browser (headless Chromium via Playwright) and **visually inspect the captured PNG screenshots** before and after changes.
- Fix `components.TimeInput` (and shared `field-picker` CSS/markup if affected, without breaking `DateTimeInput`) so the 24-hour time picker popover always anchors cleanly to its field/trigger inside dialogs (including when the dialog is scrolled), stays within the viewport at mobile (`390px`) and desktop (`1280px`–`1440px`) widths, and works cleanly with keyboard and mouse.
- Redesign the **Weekly preview** UX in the budget editor:
  - Keep it **collapsed/hidden by default** behind a clear on-demand trigger (for example a clean button or disclosure such as "Preview week") so the budget form stays focused and uncluttered.
  - When opened, render a clean, compact, scannable 7-day (`00:00–24:00`) visual schedule without wasted whitespace, awkward wrapping, or noisy repeated text.
  - Keep it live-updated when the user edits base share or exception windows (or when Add/Remove exception re-renders the form), preserving open/closed state cleanly where sensible and working in both light and dark themes at phone and desktop widths.
  - Keep all existing backend/domain semantics from D0088 and D0089 untouched (no changes to `internal/accounts`, `internal/admin`, `internal/ratelimit`, or migrations).
- Follow `.agents/skills/dashboard-ui/SKILL.md` and the updated `.agents/skills/dashboard-ui-review/SKILL.md` (mandatory visual inspection of captured PNGs across interactive states, widths, and themes).

## Acceptance criteria

- [ ] `TimeInput` popover opens directly anchored to its Start/End field inside the account dialog (both at top of dialog and when scrolled), never clipped or detached, at `390px`, `640px`, `1024px`, and `1440px` in light and dark themes.
- [ ] `DateTimeInput` (if sharing `field-picker.css` / `picker.templ`) still renders and anchors cleanly with no regression.
- [ ] Weekly preview is hidden/collapsed by default behind a clear on-demand control, and opens into a clean, compact, legible 7-day view with no dead whitespace or broken layout in light and dark themes across phone and desktop widths.
- [ ] Visual inspection completed: before/after screenshots of every interactive state (dialog default, Start popover open, End popover open, scrolled dialog popover open, preview closed, preview open with base+exceptions and with overlap, phone + desktop, light + dark) saved in `.agents/scratch/0152/` and visually verified.
- [ ] `mise run generate` is clean, `go test -race ./internal/web/...` passes, and `mise run gate` passes.
- [ ] Temporary demo stopped by exact PID only; port `8788` (`olist-dashboard-demo`) left untouched.

## Log

- 2026-12-04: Issue opened from developer live visual feedback on `0150`/`0151`.

## Result

## Follow-ups
