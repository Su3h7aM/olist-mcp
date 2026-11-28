# 0028: Own MCP server for agents (reads)

- status: done
- agent: agent-3
- branch: issue/0028-mcp
- depends-on: 0026, 0027, 0034
- touches: internal/mcp/ (new), cmd/gateway, tests/integration
- docs: ARCH.md (MCP), README

## Goal
Phase E of `PLAN.md`: the MCP designed for agents, on the replica, with the Gateway credential and policy.

## Acceptance criteria
- [x] Use the MCP implementation decided after the spike (0034).
- [x] Streamable HTTP on the api listener; Gateway credential; tool list filtered by grant.
- [x] Agent tools for orders, customers and products: search, detail, relations, simple aggregates; labels; accounts, filters and completeness in every result; size limits; `readOnlyHint`.
- [x] Same policy layer and access log as the mirror. Isolation tests.
- [x] Gate green.

## Log

- Checked `mcp-go go-sdk/mcp/streamable.go:147` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`) against SDK `v1.8.0`. The release licence describes the transition to Apache-2.0, with MIT for contributions that retain it and CC-BY-4.0 for non-spec documentation.
- The transport uses the existing API authentication and observer. The API assembly is in `internal/gateway`, and listener routing is in `internal/server`.
- `olistmcp-src internal/sync/orders.go:194` and `internal/storage/migrations/008_orders.sql:32` (index commit `8450e1e70fa5`) led to the ready-sweep and detail-pending checks for completeness. The queries use an account-scoped snapshot. Migration `011_` exposes only scoped coverage fields and projects documented fields from standalone reference details. Direct reads of control tables and raw reference payloads remain outside the reader role's grants. The write issue used `010_` before this line entered `dev`.
- Verified the detail contract from `olist-api olist-api-v3/operations/get_pedidos-idPedido.md:1` and `olist-api-v3/operations/get_produtos-idProduto.md:1` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Checked the response schemas in the pinned OpenAPI file and used the generated label catalog.
- P0026-1 and P0026-2 apply. The tools refuse fixed filters without a defined predicate. They report partial customer and product coverage, and all reads stay on the replica. Public Host and Origin checks use `GATEWAY_MCP_ORIGIN` and the request Host. Integration sends the public Host and Cloudflare client IP to the real local API listener.
- The SDK's typed tool adapter rounded the incoming Olist ID `9007199254740993` in the wire test. The Gateway uses the SDK's existing JSON Schema module at `v0.4.3` for input schemas and decodes the original arguments into Go types after validation. This preserves `int64` IDs and adds no module to the dependency graph.
- After the rebase, updated the integration fixture to use the `admin.Actor` argument on credential changes.

## Follow-ups

- Verify the public Host and Origin through the live Cloudflare Tunnel when its origin and a Gateway test credential are available. The local API listener test simulates the forwarded Host. See `docs/status.md`.
- Check target client support before enabling sessions or SSE. The JSON transport has no stored sessions, and no target client has established a need for them. A later stateful transport must store session ID hashes and enforce a capacity limit.

## Result

The API listener serves `/mcp` with the official Go SDK `v1.8.0`. Send a Gateway bearer on each JSON POST. `tools/list` shows 11 read tools, filtered by the credential's grants. The tools search the replica, read details, find orders by customer or product, and return per-account counts or order totals. Results give the account, effective filters, labels, coverage and page limits. Customer and product coverage is partial. See `README.md` for connection settings and limits.

`mise run gate` ended with `gate: passed`. `mise run integration` passed against PostgreSQL 18 on the line rebased onto `dev` at `b351e468`. Integration covers shared Olist IDs, scoped joins and coverage, complete and partial results, fixed filters, grant changes, revocation, access logging, 64-bit IDs, and size limits. No test called the real Olist API.
