# Status

Pending items and blocked steps. Phase progress is in the checkboxes of `PLAN.md`. Issue status is in `.agents/work/issues/` (`mise run board`).

## Blocked

| item | why | owner | issue |
| --- | --- | --- | --- |
| Olist refresh rotation, token error responses, over-limit status code | documented flow is known (`docs/olist-api.md`); these details are not documented and need one live test with an authorized account | developer | 0004 |
| Pilot with one real account | needs authorized accounts and real data | developer | 0012 |
| Redirect URL for the OAuth callback | needs the public HTTPS host (not defined) | developer | 0006 |
| Service bearer for DeepORG to the Gateway | needs a secret source outside the repository | developer | 0010 |

## Open decisions

| item | notes | issue |
| --- | --- | --- |
| Cache setting (global TTL or disabled) | depends on the runtime test | 0003 |
| Reuse of the `prototype` bookmark | the developer decides keep, archive or delete (D0004) | 0001 |
| Module path `github.com/Su3h7aM/olist-mcp` | assumed from LICENSE and Git user (D0001) | 0001 |
| Is `TESTING.md` coordinator-only? | today sub-agents may add test layers and gate steps to it (issues 0009, 0013); the other governing files are coordinator-only (D0034) | - |
| Olist app budget values | limits are per account and per minute, read and write separately; the plan value of each account is not known, but `X-RateLimit-*` headers report it at run time | 0008 |

## Facts to keep in mind

- Olist API facts with sources: `docs/olist-api.md`.

- Olist limit: per account, per minute, read and write counted separately, shared by all apps of that account. Additional packages exist (+120/+80, +240/+160 per minute). Each account can have at most 5 apps. Source: Olist help center, "Aplicativos API V3 - Configurações e Utilização".
- DeepORG (`v3.23.1`): the OAuth2 `authorization_code` flow is not supported for API sources. The response cache TTL is global. See D0011 and D0021.
