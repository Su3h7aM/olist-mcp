# 0019: Dashboard foundation, login and account management

- status: done
- agent: terra
- branch: issue/0019-dashboard
- depends-on: 0016
- touches: internal/web (new), internal/admin (accounts, users, audit), internal/storage (users, sessions, audit), internal/server (web listener), internal/gateway, cmd/gateway, scripts (generate, gate check), .mise/config.toml (Tailwind CLI, templ), go.mod
- docs: TESTING.md, README.md

## Goal
Apply D0045. Build the dashboard base and move account management from the CLI to it.

## Acceptance criteria
- [x] Toolchain: templ and the Tailwind standalone CLI pinned in mise; `scripts/generate` builds templ code and CSS; generated files committed and embedded; the gate fails when they are out of date. `datastar-go`, `templ`, `golang.org/x/crypto` added (D0045).
- [x] DatastarUI components copied into `internal/web` (only those used), with their license notice.
- [x] Web listener serves the dashboard and the OAuth callback (D0042).
- [x] Users: Argon2id passwords, CLI `user create` and `user reset-password`; login, logout, server-side sessions (hash stored), `HttpOnly`/`Secure`/`SameSite=Strict` cookies, CSRF on every state change, login rate limit.
- [x] Audit trail table and writes from `internal/admin` for every administrative action.
- [x] Account pages: list with status and token validity; add account (slug, name, client ID, client secret, sealed at once); authorize or reauthorize (redirect to Olist consent, back to the dashboard with the result); rename; disable with confirmation; enable.
- [x] One account per screen: an account select at the top (grouped by Needs action, Active and Disabled) opens the account page with its status, tokens and actions. It scales to many accounts and uses the system picker on a phone. Add account is its own page.
- [x] Theme: Light, Dark and System (default). System follows `prefers-color-scheme` live. The choice persists in `localStorage`, applies on every page including sign-in, with no flash of the wrong theme and no inline script. Both palettes meet WCAG AA contrast.
- [x] The `account` CLI commands are removed (D0045).
- [x] Tests: `internal/admin` use cases, handler tests for login, CSRF refusal, session expiry, account flows against the fake Keycloak.

## Notes
Use the `design` skill direction: clean, dense admin UI, not a template look. Keep handlers thin; every rule lives in `internal/admin`.

## Log

- Pinned templ and Tailwind. Added an embedded stylesheet and a generation check that does not write to the workspace.
- Added migration 004 for users, sessions and audit. The migration runner permits the gap before issue 0018 adds migration 003. Login tests check cookie attributes, rate limits, session expiry and rotation, and CSRF.
- Reuse the OAuth state and token transactions in `internal/oauth` and `internal/storage`. Bind dashboard state to the session and attach the actor to the audit entry.
- Rebased on issue 0018. Kept API credential authentication and its access log on the API listener. The web listener serves the dashboard and OAuth callback.
- Added a local demo with four fake account states. Chromium passed sign-in, Datastar refresh, and the cross-site consent and return flow. Checked layout at 1440 px and 390 px.
- `scripts/generate --check` rejected stale CSS and stale templ output in two checks. `scripts/gate` and `scripts/integration` passed against PostgreSQL 18 after the rebase.
- UI rework. Copied the DatastarUI button, card, input, label, dialog, toast and themetoggle into `internal/web/components` (one package, plain class join instead of tailwind-merge). The theme tokens come from its `theme.css`, with AA contrast fixes and success and warning tokens. Removed the custom palette and the serif font; the text uses the system sans-serif stack, and slugs use monospace.
- Theme control with three choices in `assets/theme.js`, loaded in `<head>` from `'self'`.
- Developer review: a list of all accounts does not scale (10 or more companies) and the operator configures one account at a time. Replaced the list with an account switcher: a native select grouped by status, then one panel for the selected account. `/` opens the first account that needs action. `/go` serves the select without JavaScript. Add account is the page `/add`; its errors come back through a Datastar patch (values kept, secret cleared, `aria-invalid`, focus, no POST URL). On success, a `goto` signal opens the new account, because a redirect from an event stream needs an inline script. Removed the refresh stream: a reload shows the same data.
- Design pass with the frontend-design guidance and the impeccable skills (Operate mode): one sans family, hex tokens with one connection blue only for primary actions and focus, one panel with hairline sections instead of stacked cards, no side stripes, a modal only to confirm Disable.
- Enable: `admin.Accounts.Enable`, `storage.EnableAccount` and the `account.enable` audit entry. The account becomes active when its refresh token is still valid, and needs authorization otherwise. Disable asks for confirmation in a dialog.
- Notices are one-time toasts from a short-lived cookie that holds only a kind and a slug, so they name the account and do not come back on reload. After OAuth consent, the callback returns to the account page through a same-site refresh page, because a redirect from the provider does not carry the `SameSite=Strict` session cookie. Denied and failed are separate notices (`AuthorizationResult.Denied`). The callback page remains only when the account is unknown.
- Relative token times with the exact UTC time in `title`. Styled 404 page. SVG favicon. The login keeps the username after a failure.
- CSP: removed inline `style` attributes (the dialog hides with a class).
- Chromium at 1440 px and 390 px, in Light, Dark and System: no horizontal scroll and no CSP errors in the console. Screenshots are in `.agents/scratch/0019/rework/`.
- Security review fixes folded into the four changes: per-IP bounded login rate limiter behind a global ceiling and CSRF rotation on failed login; OAuth callback bound to a short-lived `HttpOnly` `SameSite=Lax` cookie scoped to the callback path (SHA-256 stored in `004_dashboard.sql`, constant-time check without consuming state on mismatch); CSRF enforced on all non-safe methods with `http.CrossOriginProtection`; 30 min sliding session idle timeout capped at 8 h with debounced updates; terminal password prompt without echo via `golang.org/x/term`; dashboard handler wrapped by `server.Observer`; added tests for security headers, HTML escaping, unauthenticated refusal, and listener isolation.

- Second review round (polish): one spacing scale in `components/layout.go` (section padding, field gap, action width `sm:w-44`, 44 px controls on a phone, 40 px from `sm`); stacked actions share one right edge, the top bar spans the card width. Primary action always in the title row. Toasts bottom right under dialogs. `assets/dialog.js` traps focus, gives focus back and locks scroll. No `scrollbar-gutter`. Account select shows the status in each option. Add account: Cancel, current marker, inline errors (no native bubbles, the slug hint is the error), "Enter the client secret again", Show/Hide for the secret. Rename is disabled until the name changes and shows errors inline; lengths count characters. Signed-in `/login` goes to the dashboard; "Signed out." notice; 404 keeps Sign out.
- Dead-end accounts: Edit credentials (sealed, audited `account.credentials`, keeps tokens so a rotated secret works), Delete only for an account never authorized (audited `account.delete`), and the last authorization failure (`denied`, `client`, `identity`, `error`, with time) persisted in migration 004 and shown on the account page with the next step. Success and a credentials change clear it.
- On a phone the primary action is a full-width row under the title, not beside it.
- Screenshots: `.agents/scratch/0019/polish/` (1440 and 390 px, Light, Dark, System).
- Third review round (polish): one page grid (`components.Gutter`, `components.Column`) for the header and the content, so the brand starts at the card's left edge and Sign out (now an outline button) ends at its right edge at every width. Access and Refresh token are two columns at 390 px; the rename field and Rename share one row at every width. One status model: the badge and the switcher show Active, Pending authorization, Reauthorization required or Disabled; a failed attempt is an event shown only in the card ("Last authorization attempt failed · time" and the reason). When Olist rejected the credentials, Edit credentials is the primary action and shows once; otherwise the primary action retries. The native select is now a combobox built from the DatastarUI select markup on `<details>` with links (`assets/combobox.js`): filter, arrow keys move the highlight without navigating, Enter or click opens, focus then goes to the account heading; sorted by name, the ID shows when two names match, status as a badge; on a phone, Add account is on its own row. `/go` and the sr-only button are removed. Dialogs make the background `inert`, focus the first field (Cancel in destructive dialogs), trap Tab, lock scroll and give focus back. Add account has no switcher, warns before leaving a changed form, checks required fields and the ID pattern in the browser (`assets/form.js`, same texts as the server: `admin.Missing*`, `admin.SlugRule`, `accounts.SlugPattern`) and focuses the first invalid field; "again" shows only after a typed secret was cleared. Edit credentials: the secret is optional (an empty field keeps the stored one, storage and `admin.EditCredentials`); Show/Hide shows only with content. New credentials on an authorized account set `credentials_unverified` (migration 004) until the next successful authorization; an active account shows "New credentials not verified yet" with Reauthorize as a card section. Authorization failures set no toast; success toasts are short, truncate the name and sit in the page flow on a phone. Light status tones darkened (badge text 4.97 to 5.36:1 in Light, 5.76 to 9.33:1 in Dark, measured). The disabled outline button in Dark has no fill. The Delete dialog names the account, not the slug. Empty sign-in shows "Enter your username and password." without a login attempt. The phone theme button shows the icon of the current mode. The demo seeds an account with unverified credentials and two accounts with the same name.
- Checked in headless Chromium at 1440, 1024 and 390 px in Light, Dark and System, with a keyboard pass through the switcher and the three dialogs. Edges and results: `.agents/scratch/0019/polish-r3/report.json`; screenshots in the same directory.

## Follow-ups

- The coordinator's UI panel review is pending.
- Self-host a UI typeface (for example IBM Plex Sans, OFL) in place of the system sans stack; it is a new vendored asset, so it needs a decision.
- The header does not show the name of the signed-in user: `SessionUser` returns only the user ID, and this rework did not change storage beyond Enable. Return the username from the session query to show it.
- Issue 0020 connects the credential actions and reads the audit trail. Use the audit trail for those actions.

## Result

Start `gateway serve` to apply migrations. Use `gateway user create <username>` with the password on stdin. Sign in on the web listener and use **Accounts** to add, authorize, rename, disable or enable an account. The theme control in the header selects Light, Dark or System. Session cookies are `Secure` when `GATEWAY_PUBLIC_URL` is HTTPS.

For UI review, run `scripts/dashboard-demo`. It starts a temporary PostgreSQL container and a fake Olist consent flow on loopback. It prints the URL and the test login. Press Ctrl+C to stop it. Set `GATEWAY_DEMO_PORT` to use a different web port.
