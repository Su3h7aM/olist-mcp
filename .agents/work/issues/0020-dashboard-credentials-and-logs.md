# 0020: Dashboard pages for credentials, permissions, access log and audit

- status: done
- agent: sonnet
- branch: issue/0020-dashboard-credentials
- depends-on: 0018, 0019
- touches: internal/web, internal/admin (queries only), internal/storage (log queries)
- docs: README.md

## Goal
The operator manages credentials and permissions and monitors their use in the dashboard (D0041, D0045, D0046).

## Acceptance criteria
- [x] Credentials: create (token shown once, with a copy button), list, revoke, set rate.
- [x] Permissions: choose accounts (by slug) and operations from the catalog grouped by tag; write operations shown but disabled; fixed filters per operation chosen from the catalog's query parameters (enum values as a select); warning when a detail route is granted next to a filtered list.
- [x] Access log page: filters (credential, account, operation, status, period), request detail, live view with Datastar server-sent events.
- [x] Audit page: administrative actions with actor, time and target.
- [x] Usage summary per credential and per account (requests, errors, 429).
- [x] Tests for every page handler and for the permission form validation.

## Log

- 2026-11-27: Started in workspace `agent-4`. Plan: (1) backend rules in `internal/storage`, `internal/admin` and `internal/policy`, (2) credential and permission pages, (3) access log, live view, usage and audit pages, (4) demo seed, UI review and docs. No migration.
- Outside `touches:` as queries only: credential changes wrote no audit row, so the audit page could not show them (D0045). The credential use cases now take the actor and write the audit event in the same transaction. A per-account permission edit replaces only the chosen accounts inside one locked transaction, so two edits cannot restore access that one of them removed.
- Permission model in the dashboard: grants are per credential, account and operation (migration 005). The editor applies one set of operations to the selected accounts and replaces only those accounts. Editing an account prefills its set. Saving needs at least one operation; taking an account away is **Remove access**. A revoked credential refuses every change.
- The warning rule is `admin.UnfilteredRoutes`: a granted route with an ID below a granted list that has a fixed filter. The editor asks the server for the preview on each change, so the rule exists only in Go.
- UI deviations: the checkbox and select are native controls with the DatastarUI classes, because the source components need inline styles that the CSP blocks. The credential and permission forms post to the server; only the editor warns before leaving with changes.
- Live view: `GET /log/stream` keeps the newest 50 matching rows (`admin.LiveRequests`) and replaces the list. It reads only rows with a higher ID than the last poll, once a second. `Users.Active` checks the session without moving its idle expiry. The page opens the stream with `openWhenHidden: true` and `retry: 'never'`, so Datastar never reconnects by itself. The stream ends when the session ends (it sends `goto` to the sign-in page) or when the web listener stops (`server.Listener.OnStop`, closed channel in `web.Options.Stopping`). Each write moves the write deadline past the server write timeout.
- Outside `touches:`, small changes: `internal/policy` (`Filterable`, one list of reserved parameters), `internal/server/run.go` (`OnStop`), `internal/gateway/gateway.go` (wiring), `tests/dashboarddemo` (seed and traffic), `tests/integration`.
- An unauthenticated Datastar request now gets a `goto` signal to the sign-in page. A 303 made Datastar patch the sign-in HTML into the open page.
- References that shaped code: `dashboard-ui datastarui/components/checkbox/variants.go (feb9af0c58ade31f8fefc1443b7e7e15ad413242)` for `components/checkbox.templ`; `dashboard-ui impeccable/skill/reference/operate.md:20 (2fc5e1459efbbf06d92c7306517c286bf12490cf)` for the empty states. Not from XERJ: the stream API in `datastar-go v1.2.2 datastar/sse.go` (module cache) and the fetch options in `internal/web/assets/datastar.js` (v1.0.5). The XERJ searches for a streaming pattern found nothing relevant, and the memory recall for `dashboard` was empty.
- UI review (headless Chromium, 390, 639, 640, 1024 and 1440 px, 16 pages; scripts, screenshots, `report.json` and `flows.json` in `.agents/scratch/0020/`): brand left = card left and Sign out right = card right at every width; one navigation row; no measured control under 44 px; no horizontal scroll after the switcher fix (a 58-character name overflowed by 151 px at 390 px). Lowest text contrast 5.36:1 in Light and 5.76:1 in Dark; checkbox border 5.86 and 6.43. Keyboard: visible focus on each element tabbed on the credential and access log pages, dialogs start on Cancel, trap Tab and return focus, switcher works with arrows and Enter. Light, Dark and System work, System follows live and the choice persists. Console: only the expected 400 and 404 answers. Not verified: theme flash on load, a screen reader, browsers other than Chromium, the live view through Cloudflare.
- UI deviations: input and select borders are 1.43:1 (Light) and 1.61:1 (Dark), below 3:1, from the existing `--input` token (not changed here); log rows show the UTC clock time, not a relative time, because a live list makes relative times stale; on a wide screen Tab reaches **View requests** (under the title) before the primary action on the right; **View requests** and the links in text are lower than 44 px.

## Follow-ups

- The audit trail stores only a target ID. A permission change does not say which accounts or operations changed, and a deleted account shows its ID. Both need a migration (a detail column).
- Raise the contrast of the `--input` border token to 3:1 in both themes.
- The permission editor has no "select all read operations" of a tag.
- A fixed filter on a list parameter cannot hold a value with a comma (only `marcadores` today).
- `admin.Credentials.SetPermissions` (replace all) is now used only by tests.
- A hidden live view keeps one query per second until the session ends.

## Result

Sign in to the dashboard. **Credentials** creates a credential (token shown once, with **Copy token**), switches between credentials, edits access per account, sets the rate and revokes. The permission editor grants read operations by catalog tag, with fixed filters, to one or more accounts; writes show disabled; it warns when a filtered list leaves a route by ID open. **Access log** filters by credential, account, operation, status and period, opens one request and has a live view. **Usage** counts requests, errors and 429 per credential and account. **Audit** lists administrative actions, now including every credential change. No migration. `scripts/dashboard-demo` seeds these states and sends demo requests.

Known gaps: see Follow-ups and the UI deviations in the log. The developer's visual inspection is pending.
