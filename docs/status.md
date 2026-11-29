# Status

Pending items and blocked steps. Phase progress is in the checkboxes of `PLAN.md`. Issue status is in `.agents/work/issues/` (`mise run board`).

## Blocked

| item | why | owner | issue |
| --- | --- | --- | --- |
| Olist refresh rotation, token error responses, over-limit status code | documented flow is known (`docs/olist-api.md`); these details are not documented and need one live test with an authorized account | developer | 0004 |
| Pilot PostgreSQL 18 to 19 upgrade | needs developer approval and a maintenance window. Use the [volume upgrade runbook](runbooks/gateway-compose.md#upgrade-an-existing-postgresql-18-volume) | coordinator | 0067 |
| Pilot with one real account | needs authorized accounts and real data | developer | 0012 |
| Mirror live write check | needs an authorized account and a disposable orçamento | developer | 0029 |
| Order list filters with unspecified rules (text, dates, markers, `orderBy`) and accepted date formats for the update window | contract does not define them; they stay read-through until one live check on the pilot account (P0026-1) | developer | 0026 |
| Rule of `situacao=atrasadas` on contas a receber (states, due-date boundary, clock) | contract lists the value but not the rule; the fixed filter of the collection partner stays read-through until one live check on the pilot account (P0037-1) | developer | 0037 |
| Redirect URL for the OAuth callback | needs the public HTTPS host (not defined) | developer | 0006 |
| Public MCP endpoint | local API listener tests cover the configured public Host and Origin. A live tunnel check needs the public HTTPS origin and a Gateway credential | developer | 0028 |
| Timezone used by the Olist API (UTC or America/Sao_Paulo) | dates and instants are documented as free strings with route-specific examples; the field rule is set (calendar dates stay dates, instants keep the offset received), but a live check on an authorized account must confirm how a range filter is interpreted | developer | 0060 |

## Manual module permission check (0073)

The pinned Olist OpenAPI lists tags but does not give the permission for these seven tags. On an authorized pilot account, enable one listed module at a time, authorize the application again, and check the documented routes for the tag. Use a disposable product for any write. Record the status only.

| Olist tag | Module to check |
| --- | --- |
| `Categorias de receita e despesa` | Cash |
| `Contas Financeiras` | Cash |
| `Contas Bancárias` | Bank statements |
| `Grupos de Tags` | Products |
| `Meios de recebimento` | Receiving methods |
| `Tags de Produtos` | Products |
| `Vendedores` | Users |

## Manual mirror write check

Run this on one authorized Olist account with a disposable orçamento. Use a temporary Gateway credential with the Quotes read, insert/edit and delete capabilities on that account.

1. Send `POST /v1/orcamentos?contas=<slug>` with `Content-Type: application/json` and a new `Idempotency-Key`. Use test data that the account accepts. Save the `200` response with `id` and `numeroProposta`.
2. Repeat the same request and key. Verify the same status, ID and number. In Olist, verify there is one test orçamento. Use `GET /v1/orcamentos/<id>?contas=<slug>` to verify the mirror can read it.
3. Send `DELETE /v1/orcamentos/<id>?contas=<slug>` with a different new key. Verify `204` with an empty body. Repeat the delete with the same key and verify the same response. Confirm in Olist that the record is gone. Revoke the temporary credential.
4. If any write returns `write_uncertain`, check Olist before choosing another key. If creation ran, identify and remove the test record in Olist as part of cleanup. Record the check results without credentials or payload data.

## Open decisions

| item | notes | issue |
| --- | --- | --- |
| Reuse of the `prototype` bookmark | the developer decides keep, archive or delete (D0004) | 0001 |
| Module path `github.com/Su3h7aM/olist-mcp` | assumed from LICENSE and Git user (D0001) | 0001 |
| Is `TESTING.md` coordinator-only? | today sub-agents may add test layers and gate steps to it (issues 0009, 0013); the other governing files are coordinator-only (D0034) | - |
| Olist app budget values | limits are per account and per minute, read and write separately; the plan value of each account is not known, but `X-RateLimit-*` headers report it at run time | 0008 |

## Facts to keep in mind

- Pins (D0048): `mise run outdated` reports every pin that is behind the latest stable release, each read from the file that holds it. It needs the network and is not part of the gate; run it at the start of a round.
- The `mcp-go` XERJ corpus is pinned at `13d3c71f`; D0053 pins the SDK at `v1.8.0`. Move the corpus to `v1.8.0` (`xerjctl ref update mcp-go`, then `.refs/REFERENCES.md`).
- XERJ (D0052): first Codex session must confirm that the `xerj` MCP tools load (`codex mcp list` shows the server as enabled, but does not connect). Claude Code, pi and opencode were checked on 2026-11-28. Open agent sessions need a restart to load the tools.
- Olist API facts with sources: `docs/olist-api.md`.
- Olist limit: per account, per minute, read and write counted separately, shared by all apps of that account. Additional packages exist (+120/+80, +240/+160 per minute). Each account can have at most 5 apps. Source: Olist help center, "Aplicativos API V3 - Configurações e Utilização".
- Olist OpenAPI: canonical `https://erp.tiny.com.br/public-api/v3/swagger/swagger.json` (OpenAPI 3.0.0, version 3.1, server `https://api.tiny.com.br/public-api/v3`, 148 paths). Lists use `limit` (default 100) and `offset`, and return `itens` and `paginacao`. Details in `docs/olist-api.md`.
