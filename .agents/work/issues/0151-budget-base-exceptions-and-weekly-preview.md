# 0151: Budget schedule UX upgrade — base share + exception windows, read-only 7-day preview, and reset to default

- status: done
- agent: agent-1
- branch: issue/0151-budget-base-exceptions-preview
- depends-on: 0150
- touches: internal/accounts/, internal/admin/, internal/ratelimit/, internal/storage/, internal/web/, docs/runbooks/, tests/integration/budget_test.go, tests/integration/budget_migration_test.go
- docs: docs/runbooks/go-live.md, docs/runbooks/gateway-compose.md

## Goal

Implement D0089 to make the dashboard budget scheduler effortless and crystal clear:
1. **Base share + exception windows:** In Schedule mode, the operator sets a **Base share (%)** ("All other times") and adds only the exception windows (0 or more). Uncovered times automatically use the base share, eliminating gap errors completely; only overlapping exception windows are rejected.
2. **Read-only 7-day weekly visual preview:** Show a compact, accessible 7-row (Mon–Sun) 00:00–24:00 bar preview built from the **same** expansion helper as validation/runtime, showing each band's percentage in text + distinct styling (base vs exception vs overlap) and updating live via Datastar (and on plain POST without JS).
3. **Return to environment default:** Allow operators to reset a saved account budget back to the environment default (`GATEWAY_BUDGET_DEFAULT_PERCENT`).

## Acceptance criteria

- [x] **Domain model & backward-compatible JSON (`internal/accounts/schedule.go`, `schedule_test.go`, `internal/ratelimit/`):**
  - Support `BaseShare` (`1–100%`) plus `Ranges` (0 or more non-overlapping exception ranges, using D0088's within-day semantics).
  - Any minute not covered by an exception range evaluates to `BaseShare` (no gap validation error!). Overlapping exception ranges are still strictly rejected with deterministic row-order tie-breaking naming both rows and the overlap span.
  - One shared expansion helper builds the resolved 7-day timeline (segments per weekday, including overlaps when invalid) for validation, runtime `At`, AND the dashboard weekly preview — zero duplicated logic (`AGENTS.md` non-negotiable).
  - JSON marshaling/unmarshaling is backward-compatible with legacy full-week `[]BudgetRange` arrays stored in PostgreSQL (schema-only migration 061, with no row conversion).
  - Verify `internal/ratelimit` transitions accurately between exception windows and `BaseShare` (fake-clock tests).
- [x] **Admin & storage (`internal/admin/budget.go`, `internal/storage/accounts.go`):**
  - Support saving Fixed share (`1–100%`), Schedule (`BaseShare` + exception ranges), and resetting to environment default (`nil` schedule).
  - Keep existing validation strict on `HH:MM`, `24:00` End-only alias, and `1–100%` shares.
- [x] **Dashboard UX (`internal/web/budget.go`, `budget.templ`, `internal/web/styles/`, `accounts_test.go`):**
  - Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` (Datastar-only per D0060, Solar icons per D0061).
  - Keep the clean mode choice (**Fixed share** vs **Schedule**) plus a clear way to reset to the environment default (`GATEWAY_BUDGET_DEFAULT_PERCENT`, e.g. 50%).
  - In **Schedule** mode:
    - Prominent **Base share (%)** ("All other times") input (`1–100%`).
    - Exception window rows using `components.TimeInput` 24-hour picker (`00–23` + `24:00` End, zero AM/PM).
    - **Read-only 7-day weekly preview** (Mon–Sun rows, `00:00`, `06:00`, `12:00`, `18:00`, `24:00` axis, text percentage labels on/beside segments so it never relies on color alone, clear distinction for base share vs exception windows vs overlap errors). Updates live on edits/add/remove (Datastar) and renders accurately without JS.
    - Clean responsive layout at 390 px (mobile) through 2560 px, Light/Dark/System themes, accessible contrast.
  - Update `docs/runbooks/go-live.md` and `docs/runbooks/gateway-compose.md`.
  - Run `mise run generate`.
- [x] **Verification & Full `dashboard-ui-review`:**
  - `go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/storage/... ./internal/web/...`, `mise run gate`, and focused PostgreSQL budget integration tests (`TestBudget*` / `budget_test.go`) pass.
  - Complete `dashboard-ui-review` in Chromium across all 7 widths (`390, 639, 640, 1024, 1440, 1920, 2560 px`), Light/Dark/System themes, `en-US`/`pt-BR`, contrast, no-flash, keyboard, and no-JS flow. Stop your temporary demo **by exact PID only**!

## Notes

- Read D0089 in `.agents/DECISIONS.md` and the two UX research reports in `.agents/scratch/budget-ux-research/research-luna.md` and `research-haiku.md` for reference.
- Keep `components.TimeInput` (0150) as the 24-hour clock picker.

## Log

- PostgreSQL rejected `{"base_share":50,"ranges":[]}` with SQLSTATE `23514` after migration 059. The same migration populated a legacy array and preserved a NULL default. Migration 060 changes grants. D0089 accepts P0151-1 and authorizes schema-only migration 061.

- The account timeline resolves base, exception and overlap segments in one expansion. The limiter keeps the resolved week to calculate rate changes at boundaries.
- The gateway budget adapter and the demo fixture needed the pointer schedule type. The demo now seeds a weekday exception and a base share.
- Chromium reproduced an old preview response arriving after Add. A draft selector ties each response to its form. The delayed-response test confirmed that the new row stays in the preview.

- The review fixes give each clock trigger and popover a name with its exception window number. One helper normalizes `24:00` and `00:00` in the form. `tests/integration/budget_migration_test.go` now checks four rejected JSON values against PostgreSQL. The focused migration test and gate passed. Chromium checked all four clock names and focus after Escape at 390 px in Dark theme with locale `pt-BR`.

## Follow-ups

## Result

Choose **Schedule** to set a base share and add exception windows. The preview updates while you edit. Use **Update preview** with JavaScript off. To reset, select **Use environment default** and click **Save budget**.

Migration 061 updates the JSON shape check. Legacy arrays keep their effective rates and use their first range's share as the base if an operator edits the schedule. New saves write objects and reset stores SQL NULL.

- `mise run generate`, the requested `go test -race` packages and `mise run gate` passed.
- Throwaway PostgreSQL checks passed for `TestBudgetScheduleMigration`, `TestDashboardBudgetChangeAppliesToRunningGateway` and `TestAccountCredentialsFailureAndDeletePostgres`.
- Chromium checked 56 budget combinations across 390, 639, 640, 1024, 1440, 1920 and 2560 px, Light, Dark and both System schemes, and `en-US` and `pt-BR`. There was no horizontal overflow. The preview widths were 309, 558, 543, 622, 622, 622 and 622 px. The dialog padding changes at 640 px. Measured inputs and clock triggers were 40 px high.
- Preview text contrast was at least 6.12:1, bars at least 6.05:1 and the base share field border at least 3.35:1. Chromium checked live changes, overlap focus, keyboard picker and dialog controls, persisted and live System themes, and plain POST preview, save and reset.
- The 12 blocked-stylesheet checks and 12 paint checks at 170 ms latency matched the selected theme. Header controls and content edges stayed aligned on reload and tab changes. The review recorded zero unexpected console errors.
- Review measurements and images are in `.agents/scratch/0151/`, including `report.json`, `paint.json`, `details.json` and `shots/`. The review covered the budget feature and page sizing smoke checks. Dashboard UI review items 7 and 8 cover long lists and row detail navigation outside the budget change. Cold-start paint samples showed shades within the selected theme. The dashboard copy is English, and the browser locale checks used `en-US` and `pt-BR`. The demo on port 8811 stopped by exact PID.
