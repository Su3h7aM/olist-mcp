# 0006: P1-02 OAuth callback and encrypted token storage

- status: open
- agent: terra
- branch: issue/0006-oauth-callback
- depends-on: 0005, 0004
- touches: internal/oauth, internal/storage (new migration 002 and token/state methods), internal/config (additive), cmd/gateway
- docs: ARCH.md, docs/status.md

## Goal
Authorization code flow with `state`, callback, token exchange and atomic storage. See `PLAN.md` section 6.2.

## Acceptance criteria
- [ ] `state` is random, expires, is single-use and is bound to the account.
- [ ] Callback exchanges the code and stores access token, refresh token and expiry in one transaction.
- [ ] Tests use a fake Olist OAuth server. No real endpoint is called in tests.
- [ ] Endpoint URLs come from configuration until P0-04 confirms them.

## Notes
Blocked in part by 0004 for the live values; build and test everything against a fake Keycloak (`httptest`). Read D0011, D0031, D0035, D0036, D0037 and `docs/olist-api.md` (OAuth 2.0 section).

Design guidance from the coordinator:

- `gateway account authorize <slug>`: creates a random `state` (32 bytes from `crypto/rand`, URL-safe), stores only its SHA-256 hash with the account ID, the sealed PKCE verifier (`storage.FieldPKCEVerifier`) and an expiry (`GATEWAY_STATE_TTL`, default 10 minutes), and prints the authorization URL for the operator to open. The CLI operator is the administrative session; there is no admin HTTP endpoint. Use `golang.org/x/oauth2` for the URL with `scope=openid`, `S256` challenge and `client_secret_post` (`AuthStyleInParams`). PKCE can be turned off by a setting (D0031), default on.
- `gateway serve`: an HTTP server with the callback route only (path taken from `GATEWAY_REDIRECT_URL`), listen address from `GATEWAY_LISTEN_ADDR` (default loopback, for example `127.0.0.1:8787`), timeouts on the server, and graceful shutdown on SIGINT/SIGTERM. Issue 0009 mounts the proxy and health routes here later; keep the mux construction in one function so that is a small change.
- Callback: consume the state atomically (`DELETE ... WHERE state_hash=$1 AND expires_at > now() RETURNING ...`), so a replay or an expired state fails. Handle `error=access_denied` and other provider errors as a clear failure page. Exchange the code with the verifier. Then confirm the account identity with the official endpoint `GET /info` (OpenAPI `ObterInfoContaModelResponse`, field `cpfCnpj`) before activation: store a SHA-256 fingerprint of `cpfCnpj` on the account at first authorization (new migration `002`), and on later authorizations refuse tokens whose fingerprint differs (an operator logged in to the wrong Olist account). Keep the `/info` call small (one GET with bearer and timeout, in `internal/oauth`); 0008 builds the general Olist client.
- Store the tokens and set `status = active` in one transaction: sealed access and refresh tokens, `access_expires_at` from `expires_in`, `refresh_expires_at` from `refresh_expires_in` when the provider returns it (Keycloak does; it is in the raw token response, read it with `Token.Extra`), `obtained_at`, and `version` incremented on every write.
- The callback page shows only the account slug and the company name (`razaoSocial`) on success. Never print or log tokens, codes, verifiers, client secrets or the CNPJ.
- Expose from `internal/oauth` a type that 0007 will extend with refresh, and that will implement the token interface of D0037: `Token(ctx, accountID) (string, error)` returns the stored access token while it is valid, and a typed error (`reauthorization required`, `not authorized`) otherwise. Refresh is not in this issue.
- Tests: fake Keycloak (auth/token endpoints) and fake `/info` with `httptest`. Cover: happy path, replayed state, expired state, unknown state, denied consent, token endpoint error, identity mismatch on re-authorization, PKCE verifier sent, nothing secret in logs or pages. PostgreSQL tests behind `GATEWAY_TEST_DSN` with a throwaway container, as in 0005.

## Log
- Not started.

## Follow-ups
- none

## Result
