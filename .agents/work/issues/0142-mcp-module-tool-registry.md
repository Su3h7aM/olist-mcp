# 0142: Module-tool registry, listing wrapper, schemas, and Step 2 wire-size gate

- status: open
- agent: -
- branch: issue/0142-mcp-module-tool-registry
- depends-on: 0140
- touches: internal/mcp/, tests/integration/mcp_discovery_test.go
- docs: -

## Goal

Implement Step 2 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`): build the module × capability MCP tool registry (56 tools: 26 `_read`, 19 `_write`, 10 `_delete`, 1 `describe`) from the catalog and read model, unify tool listing and annotations serialization, separate compact discovery schemas from envelope-only runtime schemas, add the reviewed destructive table, and run the binding Step 2 real-transport wire-size gate.

## Acceptance criteria

- [ ] **Startup non-empty-module invariant:** Every registered read root and document kind must resolve to exactly one non-empty catalog module; startup refuses registration with an error naming the offending resource, kind (`root` or `document`), and empty/invalid module.
- [ ] **Generated module-tool registry:** Builds `<module>_read`, `<module>_write`, `<module>_delete`, and `describe` strictly from the catalog offered-levels helper (`0140`) and read model (`<module>_read` exists iff the module has >=1 read root or document kind). Bijection test proves all 143 write operations map to a unique `(tool, action)` matching `op.Scope()` and every root/document kind maps to a unique `_read` tool.
- [ ] **One listing wrapper:** Replaces `writeListing` (`internal/mcp/tools.go:139-155`). Always serializes all four annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) with non-nil `*bool` pointers, verified even under `MCPGODEBUG=hintomitempty=1`.
- [ ] **Reviewed destructive table:** Add reviewed TSV/table next to `internal/mcp/write_descriptions.tsv` with one row per operation (test verifies all 143 operations have one row). `_write` sets `destructiveHint: true` when any of its actions replaces/removes/cancels/reverses state.
- [ ] **Discovery vs envelope-only runtime schemas:** Discovery schemas slice `entity`, `action`, and `document.kind` enums to the caller's grants, generate per-tool runnable nested `include` examples (`limit: 2`, omitted where no permitted path exists), keep `order_by` as `array` of `object`, include delete-scope first lines and cross-module effect warnings. Runtime schemas are envelope-only with `additionalProperties: true` and untyped `body: {}` so grant resolution runs before strict validation.
- [ ] **Binding Step 2 wire-size gate:** Measure actual UTF-8 JSON-RPC wire bytes on the real transport with 6 accounts AND with the configured maximum account count (`tests/integration/mcp_discovery_test.go:133-138`), recording per-tool sizes. Must be `< 50,000 B` hard bound and `<= 45,000 B` target (applying Cut 5 fallback if needed; escalate to coordinator if neither meets both targets).

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11) for exact schema shapes, per-tool caps, never-cut rules, and Cut 5 fallback.
- Wait for `0140` to merge before starting.

## Log

## Follow-ups

## Result
