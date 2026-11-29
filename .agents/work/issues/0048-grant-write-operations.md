# 0048: Grant write operations in the dashboard

- status: open
- agent: agent-2
- branch: issue/0048-grant-writes
- depends-on: 0046
- touches: internal/admin (grants, credentials), internal/web (permissions, catalog view), internal/catalog (only the grantable rule, if it must move), tests/integration, tests/dashboarddemo
- docs: docs/olist-api.md ("Route allowlist of the gateway" still says the Gateway forwards only GET), README (if it describes grants)

## Goal
The developer cannot grant any operation other than GET in the credential permission editor. The cause is in the Gateway, not in Olist: `admin.Ungrantable` (`internal/admin/grants.go:43`) still holds the v0.1 rule "only read operations can be granted" from D0041. D0047 (whole API, reads and writes) and D0055 (write idempotency key) came later. The write path exists for `pedidos` and `orcamentos` (`catalog.Operation.MirrorWrite`, `internal/proxy/writes.go`, MCP write tools in `internal/mcp/writes.go`), and `internal/admin/credentials.go:236` already accepts `MirrorWrite` operations. The form (`grants.go:100`, `internal/web/catalog.go:22`, `internal/web/permissions.go:97`) still blocks them. So no credential can get a write tool (live MCP report, section 2: "21 write tools ... none appears in this credential").

The Gateway cannot know in advance what the Olist application or the ERP user allows: the OAuth scope carries no permissions (granted scope `openid email offline_access`, `docs/olist-api.md`), and Olist answers `403` when a call is not allowed. The operator needs to see that.

## Acceptance criteria
- [ ] One rule decides which operations can be granted: reads that answer JSON, and every write that the write path supports. Every caller uses it; no second check that disagrees (today `credentials.go` and `grants.go` disagree).
- [ ] The permission editor lets the operator grant those writes. Writes and deletes are clearly marked (write / destructive) and never pre-selected; nothing is granted by default (D0047). Operations that the Gateway cannot serve yet stay visible with a short reason.
- [ ] A granted write appears as an MCP write tool and works through the mirror with `Idempotency-Key`, for that credential and account only. Tests prove it, including that an ungranted write stays invisible and refused.
- [ ] When Olist answers `403` for an account and operation, the dashboard shows it next to that operation in the permission editor for that account (for example "Olist denied this on 2026-11-29: check the application permissions in Olist and authorize the account again"). The client gets what Olist gives (API) or an agent-level error without Gateway internals (MCP, D0058).
- [ ] `docs/olist-api.md` describes the current allowlist.
- [ ] Dashboard skills followed (`.agents/skills/dashboard-ui`, review evidence from `dashboard-ui-review`). Gate and integration green.

## Notes
- Write coverage beyond `pedidos` and `orcamentos` is not in this issue (G6 is a later slice). List what you find under Follow-ups.

## Log

## Follow-ups

## Result
