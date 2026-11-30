# 0101: Isolated sandbox: pilot data copy, fake Olist, read and write credential

- status: in-progress
- agent: agent-3
- branch: issue/0101-sandbox
- depends-on: -
- touches: cmd/olist-fake (new), internal/olistfake (new), scripts/sandbox* (new mise tasks), .mise/config.toml (task entries only), docs/sandbox.md (new), tests
- docs: docs/sandbox.md

## Goal

Developer, 2026-11-30: validate every read and write of the MCP in an isolated test environment made from a copy of the pilot database (real data, good for tests), never against the real Olist. The developer then repeats only the validated steps on the real account.

Writes go to Olist first (D0051). A copied database still holds the account's sealed Olist token. So the sandbox must be isolated in two independent ways:
1. Its Gateway runs with a new encryption keyring, so it cannot decrypt the copied tokens; the sandbox replaces the account tokens with fake tokens sealed by the sandbox key.
2. Its `GATEWAY_API_URL` and `GATEWAY_TOKEN_URL` point to a local fake Olist. The sandbox start script refuses to start when either URL does not resolve to a loopback or sandbox network address.

## Acceptance criteria

- [ ] `mise run sandbox-up`: copies the pilot database (`pg_dump` from `olist-pilot_postgres_1`, read only) into a new PostgreSQL container, starts the fake Olist and a Gateway built from the current workspace, on ports that do not collide with the pilot (8090, 8787, 8788). `mise run sandbox-down` removes all of it. `mise run sandbox-reset` restores the copy. All state lives under an ignored directory (`.agents/scratch/sandbox/` or a podman volume); nothing from the copy enters the repository, a log or a test fixture.
- [ ] The fake Olist (`internal/olistfake`, served by `cmd/olist-fake`) is driven by the pinned contract: it answers every GET from data seeded from the copied replica (`raw` and `detail` columns), with the contract's paging, filters it can support, and 404; it accepts every mutation, checks the body against the contract request schema (required fields, types, enums), applies it to its own state (create returns a new ID, update changes the record, delete removes it), and records each call. It also serves the OAuth token endpoint for the fake tokens. It answers 429 when asked to (a control endpoint), so retries can be tested.
- [ ] The sandbox creates one Gateway credential with read and write grants for every operation of the sandbox account, and writes its token to a file under the ignored directory (never printed).
- [ ] `mise run sandbox-check`: an end-to-end script that calls the sandbox MCP: one `read` per entity, and each write tool with a valid body built from the contract, then reads the record back through `read` and checks the change in the replica. It prints one line per tool: tool, status, and the cause on failure. Write tools that 0099 has not landed yet are reported as `missing`, not as a failure of the script.
- [ ] Guard tests: the start script exits non-zero with a non-loopback Olist URL; the fake refuses to start without its seed.
- [ ] POSIX `sh` scripts with mise annotations (AGENTS.md). `mise run gate` green. Integration tests that use `internal/olistfake` are welcome but not required.

## Notes

- Read D0051, D0055, `internal/config/config.go` (`GATEWAY_API_URL`, `GATEWAY_TOKEN_URL`, keyring settings), `internal/keyring`, the pilot compose setup used by `~/.config/olist-mcp/bin/update-services` (read only; do not run it, and do not touch the pilot containers except the read-only `pg_dump`).
- The fake must never forward a request to a real host.
- Reuse what the integration tests already have for a fake Olist if it fits; do not keep two fakes with the same logic (move the shared part into `internal/olistfake`).
- No migration expected.

## Log

- 2026-11-30, coordinator: P0101-1 accepted as proposed. The fake serves fictional documents (fixed fictional bytes, the content type of the contract) for invoice IDs that exist in the seed; no document bytes come from real data (D0068 stays). Mark the proposal and its index line `accepted` in this change. Implement the whole issue now; choose reasonable defaults for any other question and record them here.

- The pinned contract has 232 operations, including 89 GETs. `olist-api olist-api-v3/operations/get_notas-idNota-comprovante.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`) defines a document GET. D0068 says its bytes are not stored in the replica. P0101-1 asks how the fake should answer it.
- `tests/mockolist/api.go:44` and `tests/mockolist/writes.go:20` show that the existing fake covers selected fictional routes and writes, not the complete contract. No implementation has been made.
- The fake uses `internal/catalog/catalog.go` and the verified local OpenAPI document together. The generated catalog supplies route and parameter matching. The document supplies request and response schemas. `internal/sync/parity_test.go:18` identifies the registry fields that map GETs to the replica.
- The default sandbox ports use the 18xxx range. The host already has listeners on 8090, 8787, and 8788.
- The fake accepts JSON and multipart requests with the pinned schemas. Its call history records only operation IDs and status codes. It uses `internal/replica/registry.go:18` for snapshot route bindings and `internal/replica/registry_f.go:48` for invoice and marker bindings. The order service enforces the contract detail fields in `internal/replica/orders.go:25`, which the fake projects before it returns a new or changed order.
