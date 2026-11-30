# 0119: Budget share: environment default, dashboard override

- status: done
- agent: agent-10
- branch: issue/0119-budget-share-default
- depends-on: none
- touches: internal/ratelimit, internal/config, internal/accounts, internal/storage (migration), internal/admin, internal/web (budget share form), docs (configuration, runbook), tests
- docs: docs/configuration (or where GATEWAY_BUDGET_* is documented), docs/runbooks/go-live.md

## Goal

Developer decision (2026-11-30, pending record as D0080): the environment sets the default percentage of the Olist limit. A share set in the dashboard takes precedence. For example, an operator can set 100% for an account that only the Gateway uses. The Gateway then uses the full limit Olist reports.

## Target behavior

- New variables `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT` (1..100, default 50): the share for an account with no dashboard value. Replace the constant `DefaultBudgetPercent` as the source of the default (one definition).
- The account share in the dashboard is optional: "use the default (N%)" or an explicit 1..100. Store "not set" as NULL. Migration: keep existing explicit values; rows that only hold the old default 50 cannot be told apart, so keep them as stored (note it in the log); new accounts get NULL.
- Effective rate = share × the limit Olist reports (`X-RateLimit-Limit`). Before the first successful response reports a limit, use the lowest documented Olist plan limit for that request type. The base is a code constant, and the share is the only operator setting for the per-minute rate.
- Remove `GATEWAY_BUDGET_PER_MINUTE`, `GATEWAY_BUDGET_WRITE_PER_MINUTE` and `GATEWAY_BUDGET_RESERVE`. If one is set, startup fails and names the replacement share variable. Keep the burst, concurrency, block and retry behavior.
- Dashboard shows, per account, the configured share or "default (N%)", and the effective calls per minute when a limit is known.
- Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` for the dashboard part.

## Acceptance criteria

- [x] Unit tests for `effectiveRate`: default only; explicit 100% gives the full reported limit; explicit 25%; no reported limit yet (documented base limit); limit change at runtime.
- [x] Migration and storage tests (NULL = default; explicit kept).
- [x] Config tests: new variables, range errors, a removed variable set -> start fails with a clear message.
- [x] Dashboard: set default / explicit, with tests in the existing web test style.
- [x] Docs and go-live runbook updated (preflight reports the default shares).
- [x] `mise run gate` green; focused integration only (rule-integration.md).

## Log

- The developer clarified that the share is the only setting for the per-minute rate. The read and write defaults use `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT`. Remove the three legacy variables and reject them at startup. Keep existing values of 50% because the migration cannot tell them apart from explicit choices.
- Use the lowest documented Olist plan limit of 30 calls per minute for both request types until Olist reports a limit for that request type. Keep fractional rates so a small share does not get rounded up. A response with zero remaining calls still blocks that request type until reset. See `docs/olist-api.md` under Request limits.
- Use zero in the Go override to represent inheritance. Store it as SQL NULL. Migration 050 removes both column defaults and both NOT NULL constraints and keeps the range constraints.
- The related changes outside the listed packages update the proxy fixtures, the sandbox environment, and `scripts/preflight`. Preflight calls `gateway budget-config` in the running container to get the same defaults and validation that startup uses.
- XERJ references used from `olistmcp-src` (base commit `5695e0c1`): `internal/ratelimit/ratelimit.go:136`, `internal/ratelimit/budget.go:46`, `internal/ratelimit/observe.go:13`, `internal/gateway/budgets.go:35`, `internal/storage/accounts.go:48`, `internal/admin/accounts.go:140`, and `internal/web/budget.templ:13`. The API corpus did not contain the plan limits table. The public Olist help page linked in `docs/olist-api.md` supplied the startup base.

## Result

The base Compose file passes both default shares into the Gateway service. Both tracked backup overrides inherit the service environment. The Compose shim resolved that environment and verified preflight output of 65% read and 37% write when set, and 50% for both when unset.

Clear either share field in the account dialog and save to use its environment default. The account dialog and Usage show calls per minute when Olist has reported the corresponding limit. Existing overrides stay set after the upgrade. Startup lists the replacement name when a removed variable is set.

The gate passed on `dev` at `b28ab087`. Eight focused PostgreSQL integration tests and `TestAccountCredentialsFailureAndDeletePostgres` passed. The dashboard demo passed keyboard save, JavaScript-disabled save, and 28 width and theme measurements. Both inputs and Save budget were 40 px high with no horizontal overflow. The demo does not supply a reported limit in this view. The PostgreSQL dashboard test verified the effective rate in rendered HTML. Preflight was checked with local probe responses and a Compose shim that invoked the built Gateway.

After the Compose correction, preflight and `mise run compose-check` passed. On `dev` at `8961b06c`, the gate and the focused integration tests stopped during compilation. The base added replica code that refers to `Collection` and `ResourceSpec.Collection`, which are missing on that revision. The Compose correction has no replica changes.
