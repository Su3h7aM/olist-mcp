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

