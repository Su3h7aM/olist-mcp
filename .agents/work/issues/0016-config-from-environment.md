# 0016: Configuration only from environment variables

- status: in-progress
- agent: sol
- branch: issue/0016-env-config
- depends-on: -
- touches: internal/config, internal/keyring, internal/gateway, internal/storage (migrate at start only), cmd/gateway, tests/integration (env setup only), docs/olist-api.md (none), TESTING.md (env names)
- docs: TESTING.md

## Goal
Apply D0043. Remove every configuration file. The Gateway reads only `GATEWAY_*` environment variables; secrets may come from `<NAME>_FILE`.

## Acceptance criteria
- [ ] One shared helper reads a secret from `NAME` or `NAME_FILE` (error when both are set, or when the file is empty or missing). Used for `GATEWAY_DATABASE_URL`, `GATEWAY_ENCRYPTION_KEYS` and `GATEWAY_METRICS_TOKEN`. The old `GATEWAY_DATABASE_URL_FILE`-only and `GATEWAY_KEY_FILE` behavior is replaced, not kept beside it.
- [ ] `GATEWAY_ENCRYPTION_KEYS`: `id:base64key[,id:base64key...]`, first key active. The keyring loads from this value; no JSON. Errors never print key material. Package doc explains rotation.
- [ ] `GATEWAY_PUBLIC_URL` (base URL of the web listener); the OAuth redirect URL is `GATEWAY_PUBLIC_URL` + `/oauth/callback`. `GATEWAY_REDIRECT_URL` is removed.
- [ ] `GATEWAY_SERVICE_TOKEN(_FILE)` stays for now: issue 0018 replaces it with credentials. Do not remove it here.
- [ ] `gateway serve` applies pending migrations at start (existing runner and advisory lock). The `migrate` command is removed.
- [ ] Unit tests for the helper and the key list parser; integration tests use the new variables; `scripts/gate` and `scripts/integration` pass.
- [ ] `## Result` lists every variable with its default.

## Notes
The `account` CLI commands stay until the dashboard replaces them (issue 0019). Keep `internal/config` as the only place that reads the environment.

## Log

- Replaced the legacy settings and updated all keyring callers. PostgreSQL integration tests on `dev` stopped during setup because their budget settings exceeded the short limit from D0040. The new setup uses the shared limit.

## Follow-ups

## Result
