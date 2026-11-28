# 0045: Budget share per account and sync without a fixed cap

- status: done
- agent: agent-1
- branch: issue/0045-budget-share
- depends-on: 0042
- touches: internal/ratelimit, internal/storage (migration 017), internal/admin, internal/gateway (wiring), internal/web (account settings and Usage page only), tests/integration
- docs: docs/runbooks/gateway-compose.md (settings), TESTING.md if checks change

## Goal
D0057. Each Olist account has its own per-minute limit, and other automations of the account may use it too. Today all accounts get the same global budget, and sync has a fixed cap of 25% of the read rate. In the first live pilot (about 23,700 records) the initial load would take about a day while most of the limit stayed unused.

Give the operator a setting per account for the share of the Olist limit that the Gateway may use, and let sync use what clients leave inside that share.

## Acceptance criteria
- [x] Per account, a share of the Olist per-minute limit for reads and one for writes (percent, default 50%), stored with the account, edited in the dashboard (account detail), audited, applied without a restart.
- [x] The rate still comes from `X-RateLimit-Limit` and the header reserve still makes the Gateway wait when other applications use the limit (D0032, D0040 stay).
- [x] Sync has no fixed cap: it uses the part of the share that live and read-through do not use. A small part of the share always stays free for clients, so a live request never waits behind sync for more than one short-limit interval. Tests prove both: an idle account lets sync use its full share minus the client reserve; a burst of live requests gets served first.
- [x] The Usage page shows per account the share and the recent use by lane.
- [x] Accounts stay isolated: one account's setting or use never changes another's budget.
- [x] Existing environment values stay the global ceiling and the default; remove `GATEWAY_BUDGET_SYNC_PERCENT` only if nothing needs it, and say so in the runbook.
- [x] Gate and integration green.

## Coordination
agent-4 works on `internal/web` in 0044 (tabs, Sync page, log filters). Your web change is limited to the account detail and the Usage page; keep it small and additive, and rebase onto `dev` when 0044 merges.

## Log

- P0045-1 asks how to reserve client capacity when the burst or concurrency setting is one.
- The coordinator accepted P0045-1. Burst and concurrency must each be 2 to 4. Sync reserves one slot and one read token. Before Olist reports a valid limit, apply the share to the environment ceiling. After that, use the lowest of the ceiling, the share of the reported limit, and the limit less the header reserve. Keep the one-request floor.
- Migration 017 adds both shares. The audited update returns the account ID after commit. PostgreSQL tests passed for defaults, constraints, audit rollback, and isolation. The `internal/accounts` change defines the shared account setting and its validation.
- The ratelimit, config, and proxy race tests passed. With an Olist read limit of 80 and share of 50%, idle sync started 40 requests in one minute and left a token for a live request. Under a burst at 60 requests per minute, the reserved token and slot served the first live request at once. Five queued live requests started before sync used another token. `internal/config` removes the old sync percentage and uses the ratelimit capacity validation. Proxy and integration tests now use capacities of at least two.
- The PostgreSQL integration test uses fake Olist. With a stored 1% read share, the third attempt must wait and a peer account can still make requests. After a dashboard save to 100%, the next request starts without a restart.
- Rebased onto `dev` at `8318f220`, which contains 0044. Regenerated the dashboard assets and kept the 0044 control height and radius scale. The gate passed, including the secret scan.
- Chromium checked the account form and Usage card at seven widths in Light and Dark. At 390 px the card edges were 16 and 359 px, aligned with the header. The wide screen card stopped at 1440 px. Form controls were 40 px high, with 6 px control radii and 12 px card radii. There was no horizontal overflow. The lowest measured text contrast was 6.05:1 and the lowest input border contrast was 3.12:1. Keyboard open, focus return, validation, save, and save without JavaScript passed. System theme followed the device setting and reloads kept the chosen theme. With CSS blocked, first load used the selected theme. Captured reload and tab-switch frames matched the theme and used cached assets. The review checked that Ctrl-click reaches native navigation. Opening a new tab and recording first-load paint frames were not verified in headless Chromium. Measurements and captures are in `.agents/scratch/0045/`.
- The final `mise run gate` and `mise run integration` passed on the conflict-free line after the workspace repair. Integration used PostgreSQL 18 and fake Olist.

## Follow-ups

## Result

Open an account in the dashboard and edit **Olist request budget**. Each share accepts a whole number from 1 to 100 and defaults to 50%. The save applies to that account immediately and writes an audit record. Usage shows the shares and the last minute of attempts in the live, write, read-through, and sync lanes.

Sync uses idle read capacity and leaves one token and one slot for clients. The runbook gives the burst and concurrency requirements and documents the removal of `GATEWAY_BUDGET_SYNC_PERCENT`.
