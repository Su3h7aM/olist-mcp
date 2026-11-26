# 0016: Configuration only from environment variables

- status: done
- agent: sol
- branch: issue/0016-env-config
- depends-on: -
- touches: internal/config, internal/keyring, internal/gateway, internal/storage (migrate at start only), cmd/gateway, tests/integration (env setup only), docs/olist-api.md (none), TESTING.md (env names)
- docs: TESTING.md

## Goal
Apply D0043. Remove every configuration file. The Gateway reads only `GATEWAY_*` environment variables; secrets may come from `<NAME>_FILE`.

## Acceptance criteria
- [x] One shared helper reads a secret from `NAME` or `NAME_FILE` (error when both are set, or when the file is empty or missing). Used for `GATEWAY_DATABASE_URL`, `GATEWAY_ENCRYPTION_KEYS` and `GATEWAY_METRICS_TOKEN`. The old `GATEWAY_DATABASE_URL_FILE`-only and `GATEWAY_KEY_FILE` behavior is replaced, not kept beside it.
- [x] `GATEWAY_ENCRYPTION_KEYS`: `id:base64key[,id:base64key...]`, first key active. The keyring loads from this value; no JSON. Errors never print key material. Package doc explains rotation.
- [x] `GATEWAY_PUBLIC_URL` (base URL of the web listener); the OAuth redirect URL is `GATEWAY_PUBLIC_URL` + `/oauth/callback`. `GATEWAY_REDIRECT_URL` is removed.
- [x] `GATEWAY_SERVICE_TOKEN(_FILE)` stays for now: issue 0018 replaces it with credentials. Do not remove it here.
- [x] `gateway serve` applies pending migrations at start (existing runner and advisory lock). The `migrate` command is removed.
- [x] Unit tests for the helper and the key list parser; integration tests use the new variables; `scripts/gate` and `scripts/integration` pass.
- [x] `## Result` lists every variable with its default.

## Notes
The `account` CLI commands stay until the dashboard replaces them (issue 0019). Keep `internal/config` as the only place that reads the environment.

## Log

- Replaced the legacy settings and updated all keyring callers. PostgreSQL integration tests on `dev` stopped during setup because their budget settings exceeded the short limit from D0040. The new setup uses the shared limit.
- Moved migration startup into `serve`. The CLI test starts the server with an empty PostgreSQL schema and then runs account commands. The OAuth and storage test fixtures use the new key parser.
- Rebased onto `dev` after issue 0017. `scripts/gate` and `scripts/integration` passed with `GATEWAY_TEST_DSN` set to a throwaway PostgreSQL 18 server.

## Follow-ups

- Issue 0018 replaces the service bearer with credentials. Issue 0019 replaces the account commands with the dashboard.

## Result

Run `gateway serve` to apply pending migrations and open both listeners. Set one variable in each secret pair. Unset both metrics token variables to disable the metrics endpoint.

Use `id:base64key` pairs separated by commas for encryption keys. Put the active key first. Keep each old key ID and key value until you re-encrypt the stored data. The callback URL uses the public base URL followed by `/oauth/callback`.

| Variable | Default or requirement |
| --- | --- |
| `GATEWAY_DATABASE_URL` / `GATEWAY_DATABASE_URL_FILE` | Required. |
| `GATEWAY_ENCRYPTION_KEYS` / `GATEWAY_ENCRYPTION_KEYS_FILE` | Required for `serve`, `account add`, and `account authorize`. |
| `GATEWAY_SERVICE_TOKEN` / `GATEWAY_SERVICE_TOKEN_FILE` | Required for `serve`. |
| `GATEWAY_METRICS_TOKEN` / `GATEWAY_METRICS_TOKEN_FILE` | Unset. Metrics disabled. |
| `GATEWAY_PUBLIC_URL` | `http://127.0.0.1:8787` |
| `GATEWAY_LISTEN_ADDR` | `127.0.0.1:8080` |
| `GATEWAY_CALLBACK_LISTEN_ADDR` | `127.0.0.1:8787` |
| `GATEWAY_STATE_TTL` | `10m` |
| `GATEWAY_PKCE` | `true` |
| `GATEWAY_POOL_MAX_CONNS` | `16` |
| `GATEWAY_API_URL` | `https://api.tiny.com.br/public-api/v3` |
| `GATEWAY_AUTHORIZATION_URL` | `https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth` |
| `GATEWAY_TOKEN_URL` | `https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token` |
| `GATEWAY_BUDGET_PER_MINUTE` | `30` |
| `GATEWAY_BUDGET_BURST` | `3` |
| `GATEWAY_BUDGET_MAX_CONCURRENT` | `2` |
| `GATEWAY_BUDGET_RESERVE` | `10` |
| `GATEWAY_BUDGET_MAX_BLOCK` | `2m` |
| `GATEWAY_RETRY_ATTEMPTS` | `3` |
| `GATEWAY_RETRY_BASE_DELAY` | `500ms` |
| `GATEWAY_RETRY_MAX_DELAY` | `10s` |
| `GATEWAY_REQUEST_TIMEOUT` | `1m` |
| `GATEWAY_UPSTREAM_TIMEOUT` | `20s` |
| `GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES` | `10485760` |
| `GATEWAY_REFRESH_ACCESS_MARGIN` | `5m` |
| `GATEWAY_REFRESH_DEADLINE_MARGIN` | `2h` |
| `GATEWAY_REFRESH_INTERVAL` | `5m` |
| `GATEWAY_REFRESH_ATTEMPTS` | `3` |
| `GATEWAY_REFRESH_BASE_DELAY` | `500ms` |
| `GATEWAY_REFRESH_MAX_DELAY` | `5s` |

`GATEWAY_TEST_DSN` applies to tests only. The PostgreSQL tests skip when it is unset.
