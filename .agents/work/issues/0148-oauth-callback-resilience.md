# 0148: Resilient OAuth callback: drop `/info` check, log every failure, never return 502 to browser

- status: done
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

- [x] **Drop `/info` from OAuth callback (`internal/oauth/oauth.go`):** `CompleteAuthorization` validates state, exchanges the authorization code for tokens, validates `storedTokens`, and calls `SaveTokens` directly without calling `GET /public-api/v3/info`. Remove unused `info(...)` helper and keep `SaveTokens` clean (accepting empty/nil identity without breaking existing schema or stored identity hashes).
- [x] **Structured failure logging (`internal/oauth/oauth.go`):** Every failure in `CompleteAuthorization` logs a structured warning/error via `m.config.Logger` with `stage` (`state`, `provider_error`, `code`, `credentials`, `exchange`, `token_response`, `save_tokens`), `account_id` (when known), `http_status` (from `*oauth2.RetrieveError` or upstream response when present), and a sanitized `reason` (e.g. OAuth `error` code from `RetrieveError` without raw response body/tokens/secrets).
- [x] **No `502` swallowed by Cloudflare (`internal/web/accounts.go`):** When `slug != ""`, `callback` always renders `callbackRedirect(d.base, d.base+"/accounts/"+slug)` with `http.StatusOK` (so the browser always navigates back to `/accounts/<slug>` and shows the failure help card, even when `result.Status` was `502` or `400`). Keep recording `authorization_failure` and the audit event as before.
- [x] **Tests:** Update/add unit tests in `internal/oauth/`, `internal/storage/`, `internal/web/` (verifying no `/info` call is made during OAuth callback, structured log fields emitted on failure with no secret leakage, and `dashboard.callback` returning `200 OK` redirect on token-exchange/token-response failure so Cloudflare does not intercept it) and focused integration tests in `tests/integration/`. `mise run gate` passes.

## Notes

- Read D0087 in `.agents/DECISIONS.md`.
- Keep changes clean and minimal; do not drop any database column (keep `accounts.identity_hash` nullable/untouched for backward compatibility).
- Check `internal/oauth/oauth_test.go`, `internal/web/accounts_test.go`, and `tests/integration/` for tests that previously expected `GET /info` or `502` from `callbackRedirect` and update them to match D0087.

## Log

- Removed the `/info` call and `Manager.info` from `internal/oauth`. `oauth.Config.APIURL` had no other use, so it is gone too. This needed one line in `internal/gateway/gateway.go` (outside `touches:`).
- `internal/oauth/failure.go` holds the stages and the safe reasons. Only registered OAuth error codes are repeated. Provider text, error text of the transport or the database, and values from the browser are not logged.
- `SaveTokens` takes an optional identity. Without one it leaves the identity columns as they are. A given identity still binds or must match. No migration.
- The identity mismatch branch of `CompleteAuthorization` could not run any more, so it is gone.
- The fake Olist of `tests/integration` no longer answers `/info` in a special way, and the test that refused a login of another company is removed with the check.
- Added one operator sentence to `README.md` (the Gateway does not check the company) and one row to `docs/status.md` (live check).
- Dashboard rules: the web change is the response status of the callback and no markup, style or copy. I did not run the `dashboard-ui-review` browser checks; handler and integration tests cover the pages.
- Checks: `go test -race` on `internal/oauth`, `internal/storage`, `internal/web` and `internal/admin` with PostgreSQL; the full `scripts/integration` with PostgreSQL; `scripts/gate`.

## Follow-ups

- **Data protection, coordinator or developer decision.** The removed `/info` call was also the only check of D0036 that a reauthorization uses a login of the same Olist company. Now the tokens of another company are accepted for the account, and the sync and writes then use them. D0087 does not name this effect. Options: accept it and record that D0087 supersedes that part of D0036, or add a check that never blocks accounts without `/info` permission (for example compare when `/info` answers `200`).
- A callback without the browser cookie is refused in `admin.Accounts.Complete`, before `CompleteAuthorization`, and writes no log line.
- A failed exchange always records the `client` failure ("Olist did not accept the client ID or secret"), also for a `5xx` answer or a transport error. The new log tells the real cause; the account card could use the same classification.
- No production code passes an identity to `SaveTokens` now (only `cmd/olist-fake` does). `storage.ErrIdentityMismatch`, the binding code and `accounts.FailureIdentity` (still needed to show stored rows) can be reviewed after the decision above.

## Result

OAuth authorization now authenticates only: state, code exchange, token validation, save. It calls no Olist data endpoint.

Each failure in `CompleteAuthorization` writes one `WARN` line `account authorization failed` with `stage`, `reason`, and, when known, `account_id` and `http_status` (token endpoint). To diagnose an account, search the Gateway log for that message.

The dashboard callback answers `200` with the return page when the account is known, also after a failure; the account card shows the recorded failure. Without a known account it answers `400`.

Known gaps: see Follow-ups. A live check with a real account without `/info` permission is open (`docs/status.md`).
