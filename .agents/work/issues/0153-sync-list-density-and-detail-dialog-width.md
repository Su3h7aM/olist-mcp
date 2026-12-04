---
id: 0153
title: Compact uniform Sync list rows and 960px responsive Sync detail dialog
status: open
phase: 4
depends_on: []
touches:
  - internal/web/sync.go
  - internal/web/sync.templ
  - internal/web/sync_templ.go
  - internal/web/sync_test.go
  - internal/web/detail.go
  - internal/web/detail.templ
  - internal/web/detail_templ.go
  - internal/web/detail_test.go
  - internal/web/components/layout.go
  - internal/web/assets/dashboard.css
  - tests/dashboarddemo/fixture/seed.go
---

# Compact uniform Sync list rows and 960px responsive Sync detail dialog

## Problem

Live visual review of the Sync page (`user-sync-1.png`, `user-sync-2.png` in `.agents/scratch/0153/`) exposed two major UX/layout defects:

1. **Sync list rows are cluttered and wildly uneven in height.** Column 4 dumps the full comma-separated list of every behind resource (amber) and every failed resource (red) inline inside the list row. An account with many failing or behind resources expands into 10+ lines of bright amber/red text, visually overpowering the page and making every account row a completely different height.
2. **Sync detail dialog is too narrow.** The Sync container (`components.Column`) is `1440px` (`90rem`) wide, while the Sync detail dialog currently uses a narrow max-width (`max-w-2xl` / `672px`). The developer wants the Sync detail dialog to be **2/3 of the Sync container width (`960px` / `60rem`)** whenever the viewport can fit it (with its normal viewport margin), and shrink smoothly only once the viewport becomes narrower than `960px` plus margins — not proportionally shrinking at 2/3 of the viewport while the window shrinks from `1440px` down to `1000px`.

## Scope

- Inspect the developer's screenshots (`.agents/scratch/0153/user-sync-1.png` and `.agents/scratch/0153/user-sync-2.png`) and the live rendered Sync page and Sync detail dialog in headless Chromium (`/usr/bin/chromium` + Playwright), visually inspecting the PNGs before and after changes.
- **Sync list (`internal/web/sync.templ`, `internal/web/sync.go`):**
  - Remove the verbose multi-line resource-name dumps from the list rows. The per-resource breakdown and failure details already live inside the Sync detail dialog when clicking an account.
  - Replace them in the list row with a **compact, calm, uniform summary** (e.g., concise counts/status indicators such as `13 behind`, `3 failed`, or a clean single/two-line summary) so that every active account row has a **consistent, balanced height** and does not scream amber/red walls of text across the list.
  - Ensure the demo seed (`tests/dashboarddemo/fixture/seed.go`) exercises accounts with many behind/failed resources (like the developer's screenshot) so uniform row height is visibly verified.
- **Sync detail dialog width (`internal/web/sync.go`, `internal/web/detail.*`, `internal/web/components/layout.go`):**
  - Give the Sync detail dialog a responsive width of **`960px` (`60rem`, 2/3 of the `1440px` Sync container)**: stays at `960px` as the window shrinks from `1920px`/`1440px` down to ~`1000px`, and shrinks cleanly to fit with viewport gutters only when the viewport cannot fit `960px` (e.g., `900px`, `640px`, `390px`).
  - Check that the inner layout of `syncDetail` takes good advantage of `960px` on desktop while remaining clean and readable on narrow viewports (`390px`, `640px`).
  - Do not widen unrelated narrow dialogs unless appropriate; keep `WideDialog` or add a clean named width constant in `components/layout.go` following `dashboard-ui` conventions.
- Do NOT touch `internal/web/budget*`, `internal/web/components/time_input*`, `internal/web/components/picker*`, or `internal/web/styles/field-picker.css` (another agent is working on issue `0152` in parallel).
- Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` (mandatory visual inspection of captured PNGs across widths and themes).

## Acceptance criteria

- [ ] Sync list rows have a clean, uncluttered layout with uniform/consistent height across accounts even when an account has 15+ behind or failed resources (details remain inside the Sync detail dialog).
- [ ] Sync detail dialog measures `960px` wide at `1440px`, `1280px`, and `1024px` viewports, and shrinks cleanly without horizontal overflow at `900px`, `640px`, and `390px`.
- [ ] Visual inspection completed: before/after screenshots saved in `.agents/scratch/0153/` (Sync list and Sync detail dialog at `390px`, `640px`, `900px`, `1024px`, `1440px` in light and dark themes) and visually verified by opening the PNG files.
- [ ] `mise run generate` is clean, `go test -race ./internal/web/...` passes, and `mise run gate` passes.
- [ ] Temporary demo stopped by exact PID only; port `8788` (`olist-dashboard-demo`) left untouched.

## Log

- 2026-12-04: Issue opened from developer live visual feedback and screenshots (`user-sync-1.png`, `user-sync-2.png`).

## Result

## Follow-ups
