# 0034: MCP SDK spike and dependency proposal

- status: done
- agent: agent-3
- branch: issue/0034-mcp-sdk-spike
- depends-on: -
- touches: .agents/work/research/0034/, .agents/PROPOSALS.md, .agents/PROPOSALS-INDEX.md, throwaway code under .agents/scratch/0034/ only
- docs: -

## Goal
Phase D of `PLAN.md`: the Gateway serves its own MCP for agents (ARCH.md, MCP; D0051). Before 0028 builds it, decide how: the official Go MCP SDK, another library, or our own small implementation of the protocol. The choice is a dependency decision (D0035 rule), so it needs evidence and a proposal.

## Acceptance criteria
- [x] Throwaway spike (outside the module packages) that serves Streamable HTTP behind our own authentication middleware (Gateway credential), lists tools filtered per caller, returns a structured tool result with `readOnlyHint` / `destructiveHint` annotations, and handles sessions and cancellation. Measure what each option costs in code and in dependencies.
- [x] Check: latest stable version and pin, licence, transitive dependencies, protocol version supported, maintenance, fit with `net/http` and our listener layout, testability with `httptest`, any known vulnerabilities (`go-vulndb`).
- [x] Proposal `P0034-1` in `.agents/PROPOSALS.md` with a recommendation and the evidence; notes in `.agents/work/research/0034/`.
- [x] No change to the module (`go.mod`, `internal/`, `cmd/`).

## Notes
Corpus `mcp-go` (official Go SDK, pinned in `.refs/REFERENCES.md`) is indexed in XERJ. The MCP shape (tools for agent tasks, labels, completeness, size limits) is in ARCH.md and does not change here.

## Log

- Started the protocol comparison in `agent-3`. The spike uses a separate Go module and fictional grants.
- Ran both stable SDKs and a standard-library subset through the same HTTP test. All three passed five race-enabled runs. The SDKs also passed the modern request and disconnect checks. The Gateway gate passed on the rebased issue line.
- Cross-checked `mcp-go go-sdk/mcp/streamable.go:624` and `:955` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`) against the `v1.8.0` release and the wire tests. Filed `P0034-1` for the coordinator.

## Follow-ups

- Issue 0028 must check client support, tunnel Host and Origin behavior, session ID storage and capacity, and grant-aware pagination if the catalog grows. See the research notes.

## Result

[P0034-1](../../PROPOSALS.md#p0034-1-use-the-official-go-sdk-for-mcp) recommends the official Go SDK `v1.8.0`. [Research notes](../research/0034/README.md) include exact pins, code and dependency counts, protocol checks, and reproduction commands. The coordinator owns the dependency decision.
