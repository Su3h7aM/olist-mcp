# 0045: Budget share per account and sync without a fixed cap

- status: ready
- agent: -
- branch: issue/0045-budget-share
- depends-on: 0042
- touches: internal/ratelimit, internal/storage (migration 017), internal/admin, internal/gateway (wiring), internal/web (account settings and Usage page only), tests/integration
- docs: docs/runbooks/gateway-compose.md (settings), TESTING.md if checks change

## Goal
D0057. Each Olist account has its own per-minute limit, and other automations of the account may use it too. Today all accounts get the same global budget, and sync has a fixed cap of 25% of the read rate. In the first live pilot (about 23,700 records) the initial load would take about a day while most of the limit stayed unused.

Give the operator a setting per account for the share of the Olist limit that the Gateway may use, and let sync use what clients leave inside that share.

## Acceptance criteria
- [ ] Per account, a share of the Olist per-minute limit for reads and one for writes (percent, default 50%), stored with the account, edited in the dashboard (account detail), audited, applied without a restart.
- [ ] The rate still comes from `X-RateLimit-Limit` and the header reserve still makes the Gateway wait when other applications use the limit (D0032, D0040 stay).
- [ ] Sync has no fixed cap: it uses the part of the share that live and read-through do not use. A small part of the share always stays free for clients, so a live request never waits behind sync for more than one short-limit interval. Tests prove both: an idle account lets sync use its full share minus the client reserve; a burst of live requests gets served first.
- [ ] The Usage page shows per account the share and the recent use by lane.
- [ ] Accounts stay isolated: one account's setting or use never changes another's budget.
- [ ] Existing environment values stay the global ceiling and the default; remove `GATEWAY_BUDGET_SYNC_PERCENT` only if nothing needs it, and say so in the runbook.
- [ ] Gate and integration green.

## Coordination
agent-4 works on `internal/web` in 0044 (tabs, Sync page, log filters). Your web change is limited to the account detail and the Usage page; keep it small and additive, and rebase onto `dev` when 0044 merges.

## Log

## Follow-ups

## Result
