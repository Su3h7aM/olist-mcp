# Status

Pending items and blocked steps. Phase progress is in the checkboxes of `PLAN.md`. Issue status is in `.agents/work/issues/` (`mise run board`).

## Blocked

| item | why | owner | issue |
| --- | --- | --- | --- |
| Olist refresh rotation, token error responses, over-limit status code | documented flow is known (`docs/olist-api.md`); these details are not documented and need one live test with an authorized account | developer | 0004 |
| Pilot with one real account | needs authorized accounts and real data | developer | 0012 |
| Redirect URL for the OAuth callback | needs the public HTTPS host (not defined) | developer | 0006 |

## Open decisions

| item | notes | issue |
| --- | --- | --- |
| Reuse of the `prototype` bookmark | the developer decides keep, archive or delete (D0004) | 0001 |
| Module path `github.com/Su3h7aM/olist-mcp` | assumed from LICENSE and Git user (D0001) | 0001 |
| `DECISIONS-INDEX.md` lists D0048 to D0051, but `DECISIONS.md` has no entries for them (the log ends at D0047; D0052 is the next free ID) | found during the XERJ setup on 2026-11-28; the entries were removed or never merged. The coordinator restores them or marks the index | - |
| Is `TESTING.md` coordinator-only? | today sub-agents may add test layers and gate steps to it (issues 0009, 0013); the other governing files are coordinator-only (D0034) | - |
| Olist app budget values | limits are per account and per minute, read and write separately; the plan value of each account is not known, but `X-RateLimit-*` headers report it at run time | 0008 |

## Facts to keep in mind

- XERJ (D0052): first Codex session must confirm that the `xerj` MCP tools load (`codex mcp list` shows the server as enabled, but does not connect). Claude Code, pi and opencode were checked on 2026-11-28. Open agent sessions need a restart to load the tools.
- Olist API facts with sources: `docs/olist-api.md`.
- Olist limit: per account, per minute, read and write counted separately, shared by all apps of that account. Additional packages exist (+120/+80, +240/+160 per minute). Each account can have at most 5 apps. Source: Olist help center, "Aplicativos API V3 - Configurações e Utilização".
- Olist OpenAPI: canonical `https://erp.tiny.com.br/public-api/v3/swagger/swagger.json` (OpenAPI 3.0.0, version 3.1, server `https://api.tiny.com.br/public-api/v3`, 148 paths). Lists use `limit` (default 100) and `offset`, and return `itens` and `paginacao`. Details in `docs/olist-api.md`.
