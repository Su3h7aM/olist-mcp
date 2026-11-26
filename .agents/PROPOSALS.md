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
