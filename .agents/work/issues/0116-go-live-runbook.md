# 0116: Go-live runbook for the real account

- status: in-progress
- agent: agent-3
- branch: issue/0116-go-live-runbook
- depends-on: 0099, 0110, 0113, 0115
- touches: docs/runbooks (new go-live runbook), docs/status.md (manual steps column only), scripts/ (one new read-only preflight script, POSIX sh), tests for the script if it has logic
- docs: docs/runbooks, docs/status.md

## Goal

Developer, 2026-11-30: V1 in production on Monday 2026-12-01. Every read and write is validated in the 0101 sandbox; the developer then repeats only validated steps on the real account. Today the steps are scattered (docs/status.md validation table from 0110, docs/sandbox.md, runbooks, D0055 idempotency, D0065 grants, the call budget `GATEWAY_BUDGET_PER_MINUTE`). The developer needs one ordered runbook.

## Acceptance criteria

- [x] `docs/runbooks/go-live.md`: ordered steps from the current pilot to production on the real account: build and deploy, migrations, credential creation with write grants (which modules, insert/edit/delete; how to give an agent read-only vs write), call budget setting and how to choose it from the Olist plan limit (the value is a developer input; give the rule, not a number), first-load expectations (D0078 once merged), backup before the first write, the first manual write checks in the order of docs/status.md (low-risk create then update then delete on a fictional test record the developer creates, never on real business records), rollback (disable write grants, restore), and what to watch on the dashboard and logs.
- [x] Every command in it exists in the repository (check each with XERJ or by reading the script); cite the decision for each rule.
- [ ] `scripts/preflight` (read-only, POSIX sh, mise task): checks the running Gateway health and readiness endpoints, migrations at the latest number, the contract pin (reuse `scripts/lib/contract.sh`), and prints the configured budget values. It never prints a secret, never reads `~/.config/olist-mcp/` secret files, and never calls Olist. Run it against the sandbox (docs/sandbox.md) and log the output.
- [x] docs/status.md: each validated row has its manual step for the real account, in plain words.
- [x] `mise run gate` green.

## Notes

- Never touch the pilot containers and never call the real Olist API. The sandbox is yours to use.
- Do not change any production default; describe them.

## Log

- 2026-11-30: start. Workspace .workspaces/agent-3, bookmark issue/0116-go-live-runbook at dev.
- 2026-11-30: read PLAN, ARCH, TESTING, DECISIONS-INDEX (D0041 D0042 D0043 D0054 D0055 D0057 D0058 D0065), PROPOSALS-INDEX, work README, issue, docs/status.md, docs/sandbox.md, runbooks gateway-compose and postgres-backup, scripts gateway-healthcheck, gateway-smoke, sandbox-up, lib contract/postgres/sandbox, config proxy defaults, migrations to 048, budget env.
- 2026-11-30: wrote scripts/preflight (read-only POSIX sh, loopback-only base, healthz/readyz, latest migration file with optional PREFLIGHT_DSN compare, contract pin via lib/contract.sh, budget ceilings print, no secrets, no Olist). Verified: sh -n ok, no references to ~/.config/olist-mcp or Olist hosts.
- 2026-11-30: wrote docs/runbooks/go-live.md (build/deploy, migrations, module-grant credential setup, budget rule, first-load, backup, ordered fictional write checks, rollback, watch list). Every command checked: compose up/healthz/readyz/ps from gateway-compose runbook, scripts/preflight new, scripts/postgres-backup full plus pgbackrest info from backup runbook.
- 2026-11-30: preflight run 1 (fresh Gateway on 127.0.0.1:18081, empty DB, no DSN): healthz ok, readyz ok, latest file 048_pending_detail_date.sql, DB check skipped, contract pin ok, budgets 30/20/3/2/10, passed. No secret printed, no Olist call.
- 2026-11-30: preflight run 2 (same Gateway, PREFLIGHT_DSN set): latest applied 048_pending_detail_date.sql, 40 rows in schema_migrations, passed.
- 2026-11-30: pilot not touched (no sandbox-up dump, no pilot exec). Ephemeral postgres container gateway-test-pg-0116 on 127.0.0.1:50116 used instead, removed after. Sandbox full run skipped for this reason; noted for coordinator.
- 2026-11-30: docs/status.md checked: every validated row already has a plain-words manual step, zero empty cells. No edit needed.
- XERJ hits: internal/storage/storage.go:110 (advisory-lock migrate), internal/config/proxy.go:34 (budget defaults 30/20/3/2/10/2m), internal/storage/migrations/028_module_capabilities.sql (module capability matrix), docs/olist-api.md request-limits section (per-minute per-account limits, X-RateLimit headers, 429 codes).

## Log

- 2026-11-30 (review): DeepSeek review fixes. Mirror write checks now use the Olist path with `contas` (`/v1/orcamentos?contas=<slug>`). Module table regenerated from `internal/catalog/modules.json` (8 read-only, 9 read plus insert/edit, 11 full; 17 without delete). Preflight reads budget values from the running Gateway container by name and falls back to caller defaults; database access uses PREFLIGHT_DSN_FILE or PG* variables, plain PREFLIGHT_DSN is refused. Runbook cites compose.yaml, Containerfile and the runbooks instead of D0048/D0043. Every lifecycle command uses one Compose file list. Backup step runs `scripts/postgres-backup health` with BACKUP_WAL_RESERVE_KIB. Coordinator step before go-live: run the sandbox suite and preflight against it.
- XERJ hits (review): internal/catalog/catalog_gen.go (Olist paths, for example /orcamentos), internal/catalog/modules.json (capability matrix), docs/status.md:30 (mirror write check with contas).

## Follow-ups

- Coordinator step before go-live: run `mise run sandbox-up`, `scripts/preflight` with sandbox ports, and `mise run sandbox-check` on a workspace with pilot access, then log the output.
