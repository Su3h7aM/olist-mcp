# 0148: Resilient OAuth callback: drop `/info` check, log every failure, never return 502 to browser

- status: open
- agent: agent-1
- branch: issue/0148-oauth-callback-resilience
- depends-on: -
- touches: internal/oauth/, internal/storage/, internal/admin/, internal/web/, tests/integration/
- docs: -

## Goal

Implement D0087: make OAuth account authorization clean, deterministic, observable, and resilient behind Cloudflare Tunnel:
1. Remove the `GET /public-api/v3/info` call from OAuth authorization (`internal/oauth/oauth.go`) so authentication does not mix with data-endpoint permissions.
2. Add structured, secret-safe logging (`m.config.Logger`) on every failure path in `CompleteAuthorization` (`stage`, `account_id`, upstream `http_status`, sanitized `reason` / OAuth error code; never logging tokens, secrets, or PII).
3. Ensure `dashboard.callback` (`internal/web/accounts.go`) returns `200 OK` on `callbackRedirect` when `slug != ""` (so Cloudflare never intercepts a `502` and replaces the redirect page with a generic Bad Gateway screen), and never returns `502` on unknown-state `authorizationProblem` pages.

## Acceptance criteria

- [ ] **Drop `/info` from OAuth callback (`internal/oauth/oauth.go`):** `CompleteAuthorization` validates state, exchanges the authorization code for tokens, validates `storedTokens`, and calls `SaveTokens` directly without calling `GET /public-api/v3/info`. Remove unused `info(...)` helper and keep `SaveTokens` clean (accepting empty/nil identity without breaking existing schema or stored identity hashes).
- [ ] **Structured failure logging (`internal/oauth/oauth.go`):** Every failure in `CompleteAuthorization` logs a structured warning/error via `m.config.Logger` with `stage` (`state`, `provider_error`, `code`, `credentials`, `exchange`, `token_response`, `save_tokens`), `account_id` (when known), `http_status` (from `*oauth2.RetrieveError` or upstream response when present), and a sanitized `reason` (e.g. OAuth `error` code from `RetrieveError` without raw response body/tokens/secrets).
- [ ] **No `502` swallowed by Cloudflare (`internal/web/accounts.go`):** When `slug != ""`, `callback` always renders `callbackRedirect(d.base, d.base+"/accounts/"+slug)` with `http.StatusOK` (so the browser always navigates back to `/accounts/<slug>` and shows the failure help card, even when `result.Status` was `502` or `400`). Keep recording `authorization_failure` and the audit event as before.
- [ ] **Tests:** Update/add unit tests in `internal/oauth/`, `internal/storage/`, `internal/web/` (verifying no `/info` call is made during OAuth callback, structured log fields emitted on failure with no secret leakage, and `dashboard.callback` returning `200 OK` redirect on token-exchange/token-response failure so Cloudflare does not intercept it) and focused integration tests in `tests/integration/`. `mise run gate` passes.

## Notes

- Read D0087 in `.agents/DECISIONS.md`.
- Keep changes clean and minimal; do not drop any database column (keep `accounts.identity_hash` nullable/untouched for backward compatibility).
- Check `internal/oauth/oauth_test.go`, `internal/web/accounts_test.go`, and `tests/integration/` for tests that previously expected `GET /info` or `502` from `callbackRedirect` and update them to match D0087.

## Log

## Follow-ups

## Result
