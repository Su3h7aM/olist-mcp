# Proposals

Proposals from sub-agents for decisions or architecture changes. A sub-agent never decides and never edits `ARCH.md` or `.agents/DECISIONS.md`: it writes a proposal here and tells the coordinator. The decision makers are the coordinator and the developer.

Read `PROPOSALS-INDEX.md` first. It shows every proposal and its status in one line. Open this file only for the entries you need.

Rules:

- Append only. Never rewrite or reorder an entry. Merge conflicts in this file are resolved by keeping both sides.
- ID: `P<issue>-<n>`, for example `P0005-1`, `P0005-2`. The issue number keeps parallel agents from using the same ID.
- In the same commit, add the index line under `## Open` in `PROPOSALS-INDEX.md`.
- The sub-agent may continue work that does not depend on the proposal. Work that depends on it waits for the answer.
- Only the coordinator writes the `Answer` part and changes the status. An accepted proposal becomes a decision in `.agents/DECISIONS.md` (and an `ARCH.md` edit, if the design changes), written by the coordinator.

## Format

```markdown
### P0005-1: Short title

- Date: YYYY-MM-DD
- Issue: 0005
- Author: sub-agent name
- Status: open | accepted (D0040) | refused | withdrawn

**Context.** The problem, and why the task cannot go on without a decision.

**Options.** The choices considered, with their costs.

**Recommendation.** The option the author recommends, and why.

**Answer.** Written by the coordinator: the decision and the reason.
```

## Log

### P0007-1: Retry policy for uncertain refresh results

- Date: 2026-11-26
- Issue: 0007
- Author: terra
- Status: accepted (D0039)

**Context.** The task requires bounded retries for timeouts and HTTP 5xx responses. It also requires reauthorization after a failure where the provider may have rotated the token. A timeout after the request was sent, or a 5xx after the provider processed it, can have that result. The Olist documentation does not state that these failures leave the refresh token valid. The two requirements therefore overlap.

**Options.** Retry all timeouts and 5xx responses, accepting that a rotated token might be reused; or retry only failures known to occur before the request was sent, and require reauthorization for uncertain results, including 5xx responses.

**Recommendation.** Retry only failures known to occur before the request was sent. Require reauthorization for uncertain results. Revisit the policy if an authorized live test or provider documentation confirms safe retries.

**Answer.** Accepted with changes as D0039: retry uncertain failures with the same refresh token, bounded; only a definite provider answer or a commit failure after success sets reauthorization_required.

### P0009-1: Report the outcome of each token refresh

- Date: 2026-11-26
- Issue: 0009
- Author: sonnet
- Status: accepted

**Context.** The acceptance criteria of 0009 ask for refresh metrics (`PLAN.md` 6.3). A refresh happens inside `internal/oauth`, which 0009 must not edit and which is not in its `touches`. The in-progress 0007 code (read in the `terra` workspace, not merged, it can still change) has `Config.Logger` but no way to observe an outcome. The wiring cannot see it from outside: concurrent callers share one refresh, and `refresh` returns nil both for success and for an account that now needs a new consent.

**Options.**

1. Add an optional function to `oauth.Config`, called once for each refresh that asked the provider, with the account and one result of a fixed set: `success`, `reauthorization_required`, `unavailable`, `failed`. The gateway counts it as `gateway_token_refresh_total{account,result}`. Cost: a few lines in `internal/oauth` and a test.
2. No hook. Show only what the database holds at a scrape (token version, age, account state). It misses temporary failures, which change nothing in the database.
3. Parse the log lines. Fragile.

**Recommendation.** Option 1. Either 0007 adds it before it merges (for example `OnRefresh func(accountSlug, result string)`), or the coordinator allows 0009 to add it after the merge.

**Answer.** Accepted (option B): the 0009 line adds an optional refresh hook in internal/oauth after 0007 merged.

### P0026-1: Verify order list predicates that the contract does not specify

- Date: 2026-11-28
- Issue: 0026
- Author: agent-2
- Status: open

**Context.** `orderBy` has no documented sort field or tie rule. Text matching, date boundaries and marker matching are unspecified. The list gives no timestamp for the `dataAtualizacao` filter. These rules affect fixed-filter grants.

**Options.** Infer the rules from field names, or keep these filters on read-through until the upstream rules are known. A full unfiltered scan gives the upstream order directly.

**Recommendation.** Page in observed upstream order. Apply exact numeric identifiers and enums in SQL. Keep the other filters on read-through until the rules are confirmed. Verify Olist's accepted date formats for overlapping incremental windows.

### P0026-2: Define coverage for embedded order references

- Date: 2026-11-28
- Issue: 0026
- Author: agent-2
- Status: open

**Context.** The detail has `pagamento.formaRecebimento` and a documented detail route for that resource. Seller, carrier, freight mode, operation nature, e-commerce, payment medium and income and expense category lack standalone detail routes for the identities shown in the order. The carrier schema does not establish a link to contacts.

**Options.** Retain the embedded identities and fetch documented standalone details, or infer equivalents across resource schemas.

**Recommendation.** Retain embedded identities in separate account-scoped tables. Fetch documented details and refresh referenced contacts and products with their update filters. Keep the other resource routes on the live lane until their identity and list mappings are confirmed. Claim initial coverage for orders.

### P0034-1: Use the official Go SDK for MCP

- Date: 2026-11-27
- Issue: 0034
- Author: agent-3
- Status: open

**Context.** D0051 puts the Gateway's own MCP on the api listener with Gateway credentials and policy. D0035 requires a decision before issue 0028 adds a module. The spike compared three Streamable HTTP handlers over a real `httptest` socket. All three passed the shared checks for grant-filtered lists and calls, annotations, structured results, request size, session ownership, revocation and legacy cancellation. Both SDKs also passed a sessionless `2026-07-28` list and cancellation on HTTP disconnect. [Measurements and commands](work/research/0034/README.md)

**Options.**

| Option | Measured adapter | Runtime modules including SDK | Trade-off |
| --- | ---: | ---: | --- |
| Official `github.com/modelcontextprotocol/go-sdk` `v1.8.0` | 72 lines | 9, of which 5 are new to the Gateway | Typed tool schemas and structured results. Binds legacy sessions by credential ID and has an idle timeout. Uses separate stateful and stateless handlers on the same route. |
| `github.com/mark3labs/mcp-go` `v1.6.0` | 79 lines | 7, of which 6 are new to the Gateway | One handler for both versions. Has a direct tool-filter hook. The tested stateful transport needs a Gateway-owned session ownership check and expiry cleanup. MIT. |
| Standard library | 182 lines | 0 | Covers the tested legacy subset. The Gateway would own protocol updates, validation, stream behavior and session expiry. |

**Recommendation.** Use `github.com/modelcontextprotocol/go-sdk v1.8.0` at `3f3b699b2b67e1ed033a63d6651671dab53c2d32`. The Go module sum is `h1:KIvahhYqwtbeniWVPs3TcXEA7b8jEtwfBpOTAI+Urx4=`. This is the latest stable release checked on 2026-11-27. The licence is in transition to Apache-2.0 with some MIT contributions and CC-BY-4.0 for non-spec documentation. `govulncheck` found no reachable issues in the spike. The SDK had the shortest measured adapter and reuses four modules already in the Gateway. It provides typed results, session identity checks and a request body limit. [Release](https://github.com/modelcontextprotocol/go-sdk/releases/tag/v1.8.0) · [Licence](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/LICENSE)

For issue 0028, keep credential lookup and tool policy in the Gateway. Start with bounded JSON responses. Verify Host and Origin handling through the api listener and tunnel. Use one page for the first grant-filtered tool catalog. The SDK generates its cursor before filtering and the cursor can carry a hidden tool name. Before enabling legacy sessions, confirm that the design meets the rule for storing only session ID hashes and set a capacity limit. Confirm which target clients need legacy sessions or SSE. [Integration risks](work/research/0034/README.md#gateway-integration-for-issue-0028)

Source references from the spike include `mcp-go go-sdk/mcp/streamable.go:288`, `:624` and `:955`, and `mcp-go go-sdk/mcp/protocol.go:2065` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`). The stable release contains the same transport split and metadata behavior. [Stable source](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/streamable.go#L559)
