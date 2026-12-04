# 0151: Budget schedule UX upgrade — base share + exception windows, read-only 7-day preview, and reset to default

- status: in-progress
- agent: agent-1
- branch: issue/0151-budget-base-exceptions-preview
- depends-on: 0150
- touches: internal/accounts/, internal/admin/, internal/ratelimit/, internal/storage/, internal/web/, docs/runbooks/, tests/integration/budget_test.go
- docs: docs/runbooks/go-live.md, docs/runbooks/gateway-compose.md

## Goal

Implement D0089 to make the dashboard budget scheduler effortless and crystal clear:
1. **Base share + exception windows:** In Schedule mode, the operator sets a **Base share (%)** ("All other times") and adds only the exception windows (0 or more). Uncovered times automatically use the base share, eliminating gap errors completely; only overlapping exception windows are rejected.
2. **Read-only 7-day weekly visual preview:** Show a compact, accessible 7-row (Mon–Sun) 00:00–24:00 bar preview built from the **same** expansion helper as validation/runtime, showing each band's percentage in text + distinct styling (base vs exception vs overlap) and updating live via Datastar (and on plain POST without JS).
3. **Return to environment default:** Allow operators to reset a saved account budget back to the environment default (`GATEWAY_BUDGET_DEFAULT_PERCENT`).

## Acceptance criteria

- [ ] **Domain model & backward-compatible JSON (`internal/accounts/schedule.go`, `schedule_test.go`, `internal/ratelimit/`):**
  - Support `BaseShare` (`1–100%`) plus `Ranges` (0 or more non-overlapping exception ranges, using D0088's within-day semantics).
  - Any minute not covered by an exception range evaluates to `BaseShare` (no gap validation error!). Overlapping exception ranges are still strictly rejected with deterministic row-order tie-breaking naming both rows and the overlap span.
  - One shared expansion helper builds the resolved 7-day timeline (segments per weekday, including overlaps when invalid) for validation, runtime `At`, AND the dashboard weekly preview — zero duplicated logic (`AGENTS.md` non-negotiable).
  - JSON marshaling/unmarshaling is backward-compatible with legacy full-week `[]BudgetRange` arrays stored in PostgreSQL (schema-only migration 061, with no row conversion).
  - Verify `internal/ratelimit` transitions accurately between exception windows and `BaseShare` (fake-clock tests).
- [ ] **Admin & storage (`internal/admin/budget.go`, `internal/storage/accounts.go`):**
  - Support saving Fixed share (`1–100%`), Schedule (`BaseShare` + exception ranges), and resetting to environment default (`nil` schedule).
  - Keep existing validation strict on `HH:MM`, `24:00` End-only alias, and `1–100%` shares.
- [ ] **Dashboard UX (`internal/web/budget.go`, `budget.templ`, `internal/web/styles/`, `accounts_test.go`):**
  - Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` (Datastar-only per D0060, Solar icons per D0061).
  - Keep the clean mode choice (**Fixed share** vs **Schedule**) plus a clear way to reset to the environment default (`GATEWAY_BUDGET_DEFAULT_PERCENT`, e.g. 50%).
  - In **Schedule** mode:
    - Prominent **Base share (%)** ("All other times") input (`1–100%`).
    - Exception window rows using `components.TimeInput` 24-hour picker (`00–23` + `24:00` End, zero AM/PM).
    - **Read-only 7-day weekly preview** (Mon–Sun rows, `00:00`, `06:00`, `12:00`, `18:00`, `24:00` axis, text percentage labels on/beside segments so it never relies on color alone, clear distinction for base share vs exception windows vs overlap errors). Updates live on edits/add/remove (Datastar) and renders accurately without JS.
    - Clean responsive layout at 390 px (mobile) through 2560 px, Light/Dark/System themes, accessible contrast.
  - Update `docs/runbooks/go-live.md` and `docs/runbooks/gateway-compose.md`.
  - Run `mise run generate`.
- [ ] **Verification & Full `dashboard-ui-review`:**
  - `go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/storage/... ./internal/web/...`, `mise run gate`, and focused PostgreSQL budget integration tests (`TestBudget*` / `budget_test.go`) pass.
  - Complete `dashboard-ui-review` in Chromium across all 7 widths (`390, 639, 640, 1024, 1440, 1920, 2560 px`), Light/Dark/System themes, `en-US`/`pt-BR`, contrast, no-flash, keyboard, and no-JS flow. Stop your temporary demo **by exact PID only**!

## Notes

- Read D0089 in `.agents/DECISIONS.md` and the two UX research reports in `.agents/scratch/budget-ux-research/research-luna.md` and `research-haiku.md` for reference.
- Keep `components.TimeInput` (0150) as the 24-hour clock picker.

## Log

- PostgreSQL rejected `{"base_share":50,"ranges":[]}` with SQLSTATE `23514` after migration 059. The same migration populated a legacy array and preserved a NULL default. Migration 060 changes grants. D0089 accepts P0151-1 and authorizes schema-only migration 061.

## Follow-ups

## Result
