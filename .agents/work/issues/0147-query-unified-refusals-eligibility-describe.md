# 0147: Query-layer unified refusals, eligibility universe `S`, singleton account rule, and `DescribeRead` upgrades

- status: open
- agent: agent-2
- branch: issue/0147-query-refusals-eligibility-describe
- depends-on: 0140, 0141
- touches: internal/query/, internal/proxy/
- docs: -

## Goal

Implement all `internal/query/` and `internal/proxy/` prerequisites for Step 3 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`) in parallel with `0142` (`internal/mcp/`), so `0143` can wire `<module>_read` and `describe` cleanly onto tested query primitives.

## Acceptance criteria

- [ ] **Expose cursor AEAD cipher (`internal/query/cursor.go`):** Expose a read-only accessor (or constructor helper) so `internal/mcp` can reuse the server's AES-GCM cursor cipher for authenticated `describe` pagination (`0146`), with zero new key management.
- [ ] **Eligibility universe `S` & whole-query intersection (`internal/query/arguments.go`, `typed_request.go`, `read_schema.go`):**
  - Define `S` identically for `DescribeRead` and `TypedReader.Read`: explicit `accounts` after root authorization when provided, OR the root-granted default set when omitted (default omitted applies only to list/aggregate reads and `describe`). Never inspect or leak grants on accounts outside `S`.
  - `DescribeRead` lists any relation path, filter path, or dimension granted on **at least one** account in `S`, with `eligible_accounts` (subset of `S`).
  - `TypedReader.Read` requires **every** account in `S` to grant every module used by the entire query (`include`, `match`, `where`, `group_by`). When any account in `S` is ineligible:
    1. If any requested path is unavailable on **every** account in `S`, return the exact same bounded `invalidArgument` reply as an unknown path (never leaking accounts outside `S`).
    2. Otherwise compute the single intersection across the root and all requested paths: if nonempty, return the unified refusal listing `eligible_accounts`; if empty, return one bounded refusal ("no common account in the selected set grants all requested paths") without naming ungranted accounts.
- [ ] **Unified public refusals & route-guard ordering (`internal/query/typed_request.go`, `plan.go`, `dimensions.go`):**
  - Allow the caller (MCP route guard) to pass the calling module's granted entity slice so error helpers never leak entities from other modules (`typed_request.go:49-50`), and return a dedicated "entity does not support `id`" error for list-only roots like `order_items`.
  - Mask `deniedReadModule` on child relations (`plan.go:384-404`), nested `match`, and dimension paths (`dimensions.go:105-124`) as the exact same bounded `invalidArgument` refusal used for unknown paths, listing only valid granted names (keep real reason available for audit logging).
  - Ensure grant/module resolution runs before `DisallowUnknownFields()` (`typed_request.go:30-35`) so payloads with an ungranted account + unknown field fail on authorization, not unknown field.
- [ ] **Singleton `account_information_read` account rule (`internal/query/typed_request.go`):** For singleton entities without `id` (`company_details`), follow `policy.go:66-77,101-103`: omitted `accounts` resolves automatically when exactly 1 granted account qualifies and returns the explicit-account refusal when 2+ accounts qualify; passing 2+ accounts returns the single-account error.
- [ ] **`DescribeRead` upgrades (`internal/query/read_schema.go`, `dimension_schema.go`):**
  - Support `relations: []string` (multiple paths up to `maxReadDepth`), returning `unavailable_relations` identically for unknown and denied paths while still returning valid paths.
  - Root description includes depth-2 relation index (`items`, `items.product`, `customer`) with target, cardinality, key fields, `eligible_accounts`, and `"more": true` on depth-2 entries with children.
  - Provide a helper to generate a runnable nested `include` example (`limit: 2`) for any root/module's granted paths (empty when no permitted path exists) for both `describe` hints and `<module>_read` listings.
- [ ] **Tests:** Unit tests in `internal/query/` cover every item above (eligibility universe `S` with explicit/default/subset/empty-intersection, unified public-response equality for unknown vs denied relations/dimensions/accounts, step-order before `DisallowUnknownFields`, `order_items` `id` error without cross-module leak, singleton `company_details` omitted 1-account / omitted 2+-accounts / single / multiple, depth-2 index with `more: true`, `relations` batch + `unavailable_relations`, generated nested `include` example). `go test -race ./internal/query/... ./internal/proxy/...` and `mise run lint` pass.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11, "Account selection and whole-query eligibility", "Shared `describe`", "Validation order and unified public refusals").
- Parallelism rule: issue `0142` runs in parallel in `internal/mcp/`. Do **not** touch `internal/mcp/` (keep existing callers in `internal/mcp/` compiling cleanly without breaking their method signatures — add new methods or optional parameters if needed).

## Log

## Follow-ups

## Result
