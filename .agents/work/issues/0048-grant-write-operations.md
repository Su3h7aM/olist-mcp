# 0048: Grant write operations in the dashboard

- status: done
- agent: agent-2
- branch: issue/0048-grant-writes
- depends-on: 0046
- touches: internal/admin (grants, credentials), internal/web (permissions, catalog view), internal/catalog (only the grantable rule, if it must move), tests/integration, tests/dashboarddemo
- docs: docs/olist-api.md ("Route allowlist of the gateway" still says the Gateway forwards only GET), README (if it describes grants)

## Goal
The developer cannot grant any operation other than GET in the credential permission editor. The cause is in the Gateway, not in Olist: `admin.Ungrantable` (`internal/admin/grants.go:43`) still holds the v0.1 rule "only read operations can be granted" from D0041. D0047 (whole API, reads and writes) and D0055 (write idempotency key) came later. The write path exists for `pedidos` and `orcamentos` (`catalog.Operation.MirrorWrite`, `internal/proxy/writes.go`, MCP write tools in `internal/mcp/writes.go`), and `internal/admin/credentials.go:236` already accepts `MirrorWrite` operations. The form (`grants.go:100`, `internal/web/catalog.go:22`, `internal/web/permissions.go:97`) still blocks them. So no credential can get a write tool (live MCP report, section 2: "21 write tools ... none appears in this credential").

The Gateway cannot know in advance what the Olist application or the ERP user allows: the OAuth scope carries no permissions (granted scope `openid email offline_access`, `docs/olist-api.md`), and Olist answers `403` when a call is not allowed. The operator needs to see that.

## Acceptance criteria
- [x] One rule decides which operations can be granted: reads that answer JSON, and every write that the write path supports. Every caller uses it; no second check that disagrees (today `credentials.go` and `grants.go` disagree).
- [x] The permission editor lets the operator grant those writes. Writes and deletes are clearly marked (write / destructive) and never pre-selected; nothing is granted by default (D0047). Operations that the Gateway cannot serve yet stay visible with a short reason.
- [x] A granted write appears as an MCP write tool and works through the mirror with `Idempotency-Key`, for that credential and account only. Tests prove it, including that an ungranted write stays invisible and refused.
- [x] When Olist answers `403` for an account and operation, the dashboard shows it next to that operation in the permission editor for that account (for example "Olist denied this on 2026-11-29: check the application permissions in Olist and authorize the account again"). The client gets what Olist gives (API) or an agent-level error without Gateway internals (MCP, D0058).
- [x] `docs/olist-api.md` describes the current allowlist.
- [x] Dashboard skills followed (`.agents/skills/dashboard-ui`, review evidence from `dashboard-ui-review`). Gate and integration green.

## Notes
- Write coverage beyond `pedidos` and `orcamentos` is not in this issue (G6 is a later slice). List what you find under Follow-ups.

## Log

- Used `olistmcp-src internal/admin/grants.go:43`, `internal/catalog/catalog.go:66`, `internal/web/permissions.go:66`, `internal/storage/access_log.go:22`, `internal/proxy/errors.go:49`, and `tests/integration/mcp_writes_test.go:15` (index commit `1ecf2db63b77`, verified in workspace at `b43d51dda2c2`). Verified `olist-api olist-api-v3/operations/post_pedidos.md:6` and `:55` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The editor reuses the local badge component.
- Extended access-log storage and its activity service to look up the latest denial. The lookup uses account and operation, with a partial index for upstream 403 rows. It ignores rows with zero attempts and requests that record more than one account. The date is UTC and reflects a past denial within the access log retention period.
- The only change in the area shared with issue 0047 is the MCP write 403 response in `internal/mcp/writes.go`. Made no proposal.
- Chromium checked the permission editor at 390, 639, 640, 1024, 1440, 1920, and 2560 px in Light and Dark. The form was at most 1024 px wide, its left edge matched the header brand, and the Save button was 40 px high at each width. No horizontal scroll or console errors. The lowest text contrast for the new elements was 5.36:1. Tab showed a 3 px focus ring and Space toggled the write grant. System followed the OS setting, and saving worked with JavaScript off. Measurements and six screenshots are in `.agents/scratch/0048/` in the agent workspace. The review covered the editor. It did not run paint-frame capture or the checklist for other dashboard pages.

## Follow-ups

- G6 covers write routes outside `/pedidos` and `/orcamentos`.
- Multi-account read logs need a per-account upstream result before the editor can safely identify which account received a 403.

## Result

The permission editor and credential service use one rule. The editor labels writes and deletes, starts new grants unchecked, and gives a reason for unavailable operations. A grant made through the dashboard enables the MCP write tool and the mirror route for the selected credential and account. The integration test confirms that they share idempotent replay. The mirror preserves the Olist 403. The MCP write tool supplies a stable error code and recovery steps. The account editor shows the dated denial beside the operation.

`mise run gate` passed without a PostgreSQL DSN, as in CI. `mise run integration` passed with the issue's PostgreSQL container. The focused race tests for admin, web, MCP and storage also passed, with PostgreSQL enabled for storage. An initial gate run with PostgreSQL enabled collided with another package's audit rows in the same database.

