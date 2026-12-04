---
id: 0152
title: Fix budget TimeInput popover placement and redesign on-demand weekly preview UX
status: done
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

## Approved range-picker design

The developer approved one 24-hour range picker for each exception window. It selects start and end in one grid, highlights normal and overnight ranges, accepts exact typed times, provides presets and applies or cancels the draft. The existing submitted fields and budget semantics stay unchanged.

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

- [x] The unified range picker stays next to its trigger inside the account dialog at `390px`, `640px`, `1024px`, and `1440px` in light and dark themes, including during dialog scrolling.
- [x] `DateTimeInput` (if sharing `field-picker.css` / `picker.templ`) still renders and anchors cleanly with no regression.
- [x] Weekly preview is hidden/collapsed by default behind a clear on-demand control, and opens into a clean, compact, legible 7-day view with no dead whitespace or broken layout in light and dark themes across phone and desktop widths.
- [x] Visual inspection completed: before/after screenshots of every interactive state (dialog default, Start popover open, End popover open, scrolled dialog popover open, preview closed, preview open with base+exceptions and with overlap, phone + desktop, light + dark) saved in `.agents/scratch/0152/` and visually verified.
- [x] `mise run generate` is clean, `go test -race ./internal/web/...` passes, and `mise run gate` passes.
- [x] Temporary demo stopped by exact PID only; port `8788` (`olist-dashboard-demo`) left untouched.

## Log

- 2026-12-04: The coordinator approved the client-side script exception for picker draft state, hour-band highlighting, and dialog-scroll anchor refresh. Removed the unused TimeInput and kept the shared date picker helpers. Preserved the preview state on rejected saves and limited the phone popover to the dialog width. Inspected `.agents/scratch/0152/after-390-light-scrolled.png` and `.agents/scratch/0152/after-390-dark-scrolled.png`: the dialog spans x=16–359 and the panel x=16–342 in both themes. The fresh measurements are in `.agents/scratch/0152/report.json`.

- 2026-12-04: The coordinator confirmed developer approval for the unified range picker and the on-demand preview. Implemented draft selection, presets, typed minutes, overnight and full-day highlighting, validation focus, and a compact preview. Chromium did not recalculate anchor fallbacks during dialog scrolling; the picker recalculates the side while open and removes the scroll listener when closed.

- 2026-12-04: Issue opened from developer live visual feedback on `0150`/`0151`.
- 2026-12-04: Inspected baseline screenshots in `.agents/scratch/0152/before-*.png`. Started a disclosure and picker anchor change; these edits are incomplete and not verified. The developer requested a single control that selects the start and end of a time range. This needs a new interaction design for minutes and overnight ranges; reported to the coordinator before expanding the issue.

## Result

The coordinator approved the client-side script exception for picker draft state, hour-band highlighting, and dialog-scroll anchor refresh. A rejected save preserves the open preview.

The exception row has one 24-hour range picker. Select start and end hours, type exact minutes, or choose a preset; Apply copies the draft to the existing fields and Cancel discards it. The seven-day preview opens on demand and stays open when a row is added or removed. The typed fields remain usable without JavaScript.

Chromium checks passed at widths 390, 640, 1024, and 1440 in light and dark themes. At 390 px, scrolling moved the trigger from y=430 to y=610; the open panel moved to y=189–604, 6 px above it. Checked normal, overnight and equal-time full-day selections, 24:00, typed minutes, Apply, Cancel, keyboard selection and Escape, validation focus, overlap, row removal, and the access-log date picker. `go test -race ./internal/web/...` and `mise run gate` passed. The isolated demo and its database stopped; port 8788 stayed listening.

Visually inspected the following screenshots for placement, clipping, layout and theme:

- `.agents/scratch/0152/before-1440-end.png`
- `.agents/scratch/0152/before-1440-form.png`
- `.agents/scratch/0152/before-1440-preview.png`
- `.agents/scratch/0152/before-1440-start.png`
- `.agents/scratch/0152/before-390-end.png`
- `.agents/scratch/0152/before-390-form.png`
- `.agents/scratch/0152/before-390-preview.png`
- `.agents/scratch/0152/before-390-scrolled.png`
- `.agents/scratch/0152/before-390-start.png`
- `.agents/scratch/0152/after-1440-dark-collapsed.png`
- `.agents/scratch/0152/after-1440-dark-normal.png`
- `.agents/scratch/0152/after-1440-dark-overlap.png`
- `.agents/scratch/0152/after-1440-dark-overnight.png`
- `.agents/scratch/0152/after-1440-dark-preview.png`
- `.agents/scratch/0152/after-1440-dark-scrolled.png`
- `.agents/scratch/0152/after-1440-datetime.png`
- `.agents/scratch/0152/after-1440-light-collapsed.png`
- `.agents/scratch/0152/after-1440-light-normal.png`
- `.agents/scratch/0152/after-1440-light-overlap.png`
- `.agents/scratch/0152/after-1440-light-overnight.png`
- `.agents/scratch/0152/after-1440-light-preview.png`
- `.agents/scratch/0152/after-1440-light-scrolled.png`
- `.agents/scratch/0152/after-390-dark-collapsed.png`
- `.agents/scratch/0152/after-390-dark-normal.png`
- `.agents/scratch/0152/after-390-dark-overlap.png`
- `.agents/scratch/0152/after-390-dark-overnight.png`
- `.agents/scratch/0152/after-390-dark-preview.png`
- `.agents/scratch/0152/after-390-dark-scrolled.png`
- `.agents/scratch/0152/after-390-datetime.png`
- `.agents/scratch/0152/after-390-light-collapsed.png`
- `.agents/scratch/0152/after-390-light-normal.png`
- `.agents/scratch/0152/after-390-light-overlap.png`
- `.agents/scratch/0152/after-390-light-overnight.png`
- `.agents/scratch/0152/after-390-light-preview.png`
- `.agents/scratch/0152/after-390-light-scrolled.png`
- `.agents/scratch/0152/after-390-validation.png`

The wider dashboard review at 639, 1920 and 2560 px and a full contrast audit were not run; this change was checked at the four widths above.

## Follow-ups
