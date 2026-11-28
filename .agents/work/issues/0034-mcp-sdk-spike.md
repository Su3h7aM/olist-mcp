# 0034: MCP SDK spike and dependency proposal

- status: open
- agent: -
- branch: issue/0034-mcp-sdk-spike
- depends-on: -
- touches: .agents/work/research/0034/, .agents/PROPOSALS.md, .agents/PROPOSALS-INDEX.md, throwaway code under .agents/scratch/0034/ only
- docs: -

## Goal
Phase D of `PLAN.md`: the Gateway serves its own MCP for agents (ARCH.md, MCP; D0051). Before 0028 builds it, decide how: the official Go MCP SDK, another library, or our own small implementation of the protocol. The choice is a dependency decision (D0035 rule), so it needs evidence and a proposal.

## Acceptance criteria
- [ ] Throwaway spike (outside the module packages) that serves Streamable HTTP behind our own authentication middleware (Gateway credential), lists tools filtered per caller, returns a structured tool result with `readOnlyHint` / `destructiveHint` annotations, and handles sessions and cancellation. Measure what each option costs in code and in dependencies.
- [ ] Check: latest stable version and pin, licence, transitive dependencies, protocol version supported, maintenance, fit with `net/http` and our listener layout, testability with `httptest`, any known vulnerabilities (`go-vulndb`).
- [ ] Proposal `P0034-1` in `.agents/PROPOSALS.md` with a recommendation and the evidence; notes in `.agents/work/research/0034/`.
- [ ] No change to the module (`go.mod`, `internal/`, `cmd/`).

## Notes
Corpus `mcp-go` (official Go SDK, pinned in `.refs/REFERENCES.md`) is indexed in XERJ. The MCP shape (tools for agent tasks, labels, completeness, size limits) is in ARCH.md and does not change here.

## Log

## Follow-ups

## Result
