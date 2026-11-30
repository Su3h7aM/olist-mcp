# 0138: Object schemas in the write tool listing

- status: done
- agent: agent-2
- branch: issue/0138-write-listing-schema
- depends-on: -
- touches: internal/mcp (compactWriteSchema, tool listing, tests), tests/integration (MCP listing tests only if they check the compact shape), docs/mcp.md (one sentence if needed)
- docs: docs/mcp.md

## Goal

The developer connected an MCP client to the pilot. `tools/list` failed: `tools[0].inputSchema.properties.account: Invalid input` and the same for `body`. Cause: `compactWriteSchema` (`internal/mcp/write_request.go`) lists each property as an empty `jsonschema.Schema`, and `github.com/google/jsonschema-go` writes an empty schema as the boolean `true`. `true` is valid JSON Schema, but common MCP clients (Zod validators) accept only an object for each property. The client then rejects the list or drops the write tools. Go-live is 2026-12-01: urgent.

## Acceptance criteria

- [x] Every property of every listed input schema (write tools, `read`, `describe`, `read_document`) is a JSON object, never a boolean, at every depth of the listing. Check also `additionalProperties`, `items` and `not` in the listed schemas: no boolean schema anywhere in `tools/list`.
- [x] The compact write schema uses `{}` for common arguments as needed to fit the limit under P0138-1. The `body` uses the full schema's top-level type. The write listing has no `$defs`. `describe` provides the full schema.
- [x] Keep `additionalProperties` closed in a form that is an object (for example omit it in the compact listing if the full schema in `describe` and the server-side argument check still reject unknown arguments; state which in the log).
- [x] A unit test walks the JSON of the complete `tools/list` result for a credential with every grant, and fails on any boolean schema or any non-object property. Keep `TestWriteToolsCoverMirrorOperations` green.
- [x] Mind the size bounds of the existing listing and describe tests; do not raise a bound.
- [x] Gate and focused integration (MCP listing and write tests) green on your line rebased onto `dev`.

## Notes

Small change. One shared helper, no copy. Do not change describe output beyond what the criteria need.

## Log
- The draft with a type on every write property used 55,064 bytes. The coordinator accepted P0138-1 to keep the 50,000-byte limit and permit empty objects for common write arguments.
- The write listing omits `additionalProperties`. The full write schema returned by `describe` and the validator in `registerTool` reject unknown top-level arguments. The read, describe, and document listings preserve the closed schema as `{"not":{}}` in `additionalProperties`.
- XERJ hits checked in the workspace: `olistmcp-src internal/mcp/write_request.go:95`, `internal/mcp/tools.go:67`, `internal/query/read_schema.go:28`, `internal/mcp/documents.go:50`, `internal/mcp/describe.go:20`, and `tests/integration/mcp_discovery_test.go:84` (index `04902c2a116d`, workspace base `37643eec`).
- The pinned OpenAPI contract confirms the `create_order` object body and the `add_order_markers` array body. XERJ hits: `olist-api olist-api-v3/operations/post_pedidos.md:21`, `olist-api-v3/schemas/CriarPedidoModelRequest.md:11`, and `olist-api-v3/operations/post_pedidos-idPedido-marcadores.md:32` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- The wire test failed on the original booleans. It now checks all 143 write tools, `read`, `describe`, and `read_document`. It also checks that the common write schemas serialize as `{}`.
- Focused integration used `^Test(MCPCompactDiscovery|GatewayMCP(Write(s|UncertainAcrossRestart|BodyLimit))?)$` with an isolated PostgreSQL container. All five tests passed. `mise run gate` passed on `dev` base `37643eec`.

## Follow-ups

## Result

`tools/list` sends JSON objects for input schemas at every depth. Compact write entries show `{}` for `account`, `idempotency_key`, and `id`. They retain the body, query, and other path argument types. Call `describe` for the full schema. The full-grant listing uses 49,190 bytes. The listing and describe size limits passed. Pilot verification remains with the coordinator.
