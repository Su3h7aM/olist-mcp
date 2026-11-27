# 0025: Policy layer and the mirror form with `contas`

- status: done
- agent: sol
- branch: issue/0025-policy-mirror
- depends-on: -
- touches: internal/policy/ (new), internal/proxy (becomes the mirror), internal/admin (grants), internal/storage (grants), tests/integration
- docs: ARCH.md (HTTP API, Security), docs on the api listener

## Goal
One authorization layer for the API and the MCP, and the final route form of the mirror (D0051), on top of the live proxy that exists today. Later issues add the replica behind it.

## Acceptance criteria
- [x] `internal/policy`: from a credential and a request (operation, accounts, parameters) to a decision: allowed accounts, applied fixed filters, or a typed refusal. Fails closed. Used by the proxy now; designed so the MCP and replica reads use the same call.
- [x] Route form: `/v1/{olist path}` with optional `contas` (absent = every granted account; one or several slugs). List routes over several accounts merge the results, add `conta` to each item, and page over the merged result (`limit`, `offset`, `paginacao.total`) without reporting a partial page as complete. Detail and write routes require exactly one account. An ungranted or unknown account is the same 404. The old form `/v1/accounts/{slug}/...` is removed.
- [x] Grants per account and operation keep their fixed filters (check the storage model; migrate existing grants without loss).
- [x] Integration tests with the fake Olist: one account, several accounts, all accounts, fixed filter, refusal, paging across accounts.
- [x] Gate green.

## Notes
Live calls only in this issue (no replica yet). Multi-account lists spend one Olist call per account and page: document the cost.

## Log

- The current permissions combine two independent sets. The migration will keep each effective account and operation pair and its fixed filters. The live mirror uses the read connector. The durable write path is a later phase.
- The mirror combines accounts in slug order and validates page totals and item counts. The race-enabled integration suite passed with the issue PostgreSQL container.
- Migration `005_credential_operation_accounts.sql` keeps each old account and operation pair. Credentials with no accounts keep their unassigned operation filters. Authentication reads the credential and its grants in one database statement.
- The rebase used the OpenAPI parser from issue 0027. The regenerated catalog passed its tests against the pinned Olist document. `scripts/gate` and `scripts/integration` passed on the rebased line.

## Follow-ups

## Result

The live JSON read mirror serves `/v1/{olist path}`. Use `contas` to select accounts. The policy returns account-specific parameters for the mirror and future MCP and replica callers. Each combined page costs one Olist call per selected account before retries. See the API listener section in `README.md`.

The tests used the pinned OpenAPI document, fake Olist and PostgreSQL. Live Olist behavior was not checked. Live writes and the binary response route are outside the current read transport.
