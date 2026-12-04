---
id: 0153
title: Compact uniform Sync list rows and 960px responsive Sync detail dialog
status: done
phase: 4
depends_on: []
touches:
  - internal/web/sync.go
  - internal/web/sync.templ
  - internal/web/sync_templ.go
  - internal/web/sync_test.go
  - internal/web/accounts.go
  - internal/web/credentials.go
  - internal/web/permissions.go
  - internal/web/detail.go
  - internal/web/detail.templ
  - internal/web/detail_templ.go
  - internal/web/detail_test.go
  - internal/web/components/layout.go
  - internal/web/assets/dashboard.css
  - tests/integration/coverage_freshness_test.go
  - tests/integration/dashboard_demo_seed_test.go
  - tests/dashboarddemo/fixture/seed.go
  - tests/dashboarddemo/fixture/sync.go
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

- [x] Sync list rows have a clean, uncluttered layout with uniform/consistent height across accounts even when an account has 15+ behind or failed resources (details remain inside the Sync detail dialog).
- [x] Sync detail dialog measures `960px` wide at `1440px`, `1280px`, and `1024px` viewports, and shrinks cleanly without horizontal overflow at `900px`, `640px`, and `390px`.
- [x] Visual inspection completed: before/after screenshots saved in `.agents/scratch/0153/` (Sync list and Sync detail dialog at `390px`, `640px`, `900px`, `1024px`, `1440px` in light and dark themes) and visually verified by opening the PNG files.
- [x] `mise run generate` is clean, `go test -race ./internal/web/...` passes, and `mise run gate` passes.
- [x] Temporary demo stopped by exact PID only; port `8788` (`olist-dashboard-demo`) left untouched.

## Log

- 2026-12-04. Updated the integration tests for the compact list count, the resource names and status in the detail, and the larger East Depot fixture. The demo test requires the five original resources and at least 25 resources with coverage and 15 with failures.
- 2026-12-04. The dialog has one width field. The four existing wide-dialog callers in `accounts.go`, `credentials.go` and `permissions.go` use `components.WideDialog`. The dense demo account is in `tests/dashboarddemo/fixture/sync.go`, which holds the Sync fixture data.
- 2026-12-04: Issue opened from developer live visual feedback and screenshots (`user-sync-1.png`, `user-sync-2.png`).

## Result

Sync rows show plain counts of resources that are behind and resources whose last sync attempt failed. The detail dialog shows each resource, the failed resource names grouped by cause, and recovery guidance. East Depot exercises 27 behind and 18 failed resources. The current and loading accounts have the same row height as East Depot in each measured layout. The first preview showed a 2 px difference at 390 px. The final row spacing removed it.

| Viewport (px) | Active row height (px), including divider | Sync dialog width (px) |
| ---: | ---: | ---: |
| 390 | 145 | 343 |
| 639 | 145 | 592 |
| 640 | 145 | 593 |
| 900 | 145 | 853 |
| 1024 | 97 | 960 |
| 1280 | 97 | 960 |
| 1440 | 97 | 960 |
| 1920 | 97 | 960 |
| 2560 | 97 | 960 |

Results match in light and dark. At narrow widths Chromium reserves 15 px for the page scrollbar in addition to the two 16 px modal gutters. The page and dialog have no horizontal overflow. Contrast for the count text is 6.12:1 in light and 6.43:1 in dark. The full row measurements are in `.agents/scratch/0153/report.json`. The baseline measurements are in `.agents/scratch/0153/before-report.json`.

Checked click, Enter, Ctrl+click, filter retention, direct load with JavaScript off, reload, Escape with focus return, Close, backdrop dismissal, Tab inside the modal, and theme persistence. Chromium reported zero console errors on the measured Sync pages. The Add account dialog measured 1024 px at a 1440 px viewport.

Opened both reference screenshots, [user-sync-1.png](../../scratch/0153/user-sync-1.png) and [user-sync-2.png](../../scratch/0153/user-sync-2.png), and each capture in the table. The final list has one line of counts on East Depot and the long Valley account wraps on the phone. The detail uses columns on desktop and wraps the resource facts on the phone. The Close control stays visible after scrolling to the last resource.

| Viewport | Baseline PNGs | Final PNGs |
| --- | --- | --- |
| 390 px | `.agents/scratch/0153/before-list-390-light.png`<br>`.agents/scratch/0153/before-list-390-dark.png`<br>`.agents/scratch/0153/before-detail-390-light.png`<br>`.agents/scratch/0153/before-detail-390-dark.png` | `.agents/scratch/0153/after-list-390-light.png`<br>`.agents/scratch/0153/after-list-390-dark.png`<br>`.agents/scratch/0153/after-detail-390-light.png`<br>`.agents/scratch/0153/after-detail-390-dark.png` |
| 640 px | `.agents/scratch/0153/before-list-640-light.png`<br>`.agents/scratch/0153/before-list-640-dark.png`<br>`.agents/scratch/0153/before-detail-640-light.png`<br>`.agents/scratch/0153/before-detail-640-dark.png` | `.agents/scratch/0153/after-list-640-light.png`<br>`.agents/scratch/0153/after-list-640-dark.png`<br>`.agents/scratch/0153/after-detail-640-light.png`<br>`.agents/scratch/0153/after-detail-640-dark.png` |
| 900 px | `.agents/scratch/0153/before-list-900-light.png`<br>`.agents/scratch/0153/before-list-900-dark.png`<br>`.agents/scratch/0153/before-detail-900-light.png`<br>`.agents/scratch/0153/before-detail-900-dark.png` | `.agents/scratch/0153/after-list-900-light.png`<br>`.agents/scratch/0153/after-list-900-dark.png`<br>`.agents/scratch/0153/after-detail-900-light.png`<br>`.agents/scratch/0153/after-detail-900-dark.png` |
| 1024 px | `.agents/scratch/0153/before-list-1024-light.png`<br>`.agents/scratch/0153/before-list-1024-dark.png`<br>`.agents/scratch/0153/before-detail-1024-light.png`<br>`.agents/scratch/0153/before-detail-1024-dark.png` | `.agents/scratch/0153/after-list-1024-light.png`<br>`.agents/scratch/0153/after-list-1024-dark.png`<br>`.agents/scratch/0153/after-detail-1024-light.png`<br>`.agents/scratch/0153/after-detail-1024-dark.png` |
| 1440 px | `.agents/scratch/0153/before-list-1440-light.png`<br>`.agents/scratch/0153/before-list-1440-dark.png`<br>`.agents/scratch/0153/before-detail-1440-light.png`<br>`.agents/scratch/0153/before-detail-1440-dark.png` | `.agents/scratch/0153/after-list-1440-light.png`<br>`.agents/scratch/0153/after-list-1440-dark.png`<br>`.agents/scratch/0153/after-detail-1440-light.png`<br>`.agents/scratch/0153/after-detail-1440-dark.png` |
| 1920 px | — | `.agents/scratch/0153/after-list-1920-dark.png`<br>`.agents/scratch/0153/after-detail-1920-dark.png` |
| 2560 px | — | `.agents/scratch/0153/after-list-2560-dark.png`<br>`.agents/scratch/0153/after-detail-2560-dark.png` |
| 390 px, scrolled | — | `.agents/scratch/0153/after-detail-scrolled-390-light.png`<br>`.agents/scratch/0153/after-detail-scrolled-390-dark.png` |

`mise run generate`, `mise run generate --check`, `go test -race ./internal/web/...` and `mise run gate` passed. Stopped the three isolated demo runs by PID 3240852, 3258008 and 3274099. Port 8822 cleared and `olist-dashboard-demo-postgres-8822` was gone. Port 8788 was still listening.

## Follow-ups
