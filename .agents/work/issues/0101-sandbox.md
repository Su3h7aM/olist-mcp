# 0101: Isolated sandbox: pilot data copy, fake Olist, read and write credential

- status: done
- agent: agent-3
- branch: issue/0101-sandbox
- depends-on: -
- touches: cmd/olist-fake (new), internal/olistfake (new), scripts/sandbox* (new mise tasks), docs/sandbox.md (new), tests
- docs: docs/sandbox.md

## Goal

Developer, 2026-11-30: validate every read and write of the MCP in an isolated test environment made from a copy of the pilot database (real data, good for tests), never against the real Olist. The developer then repeats only the validated steps on the real account.

Writes go to Olist first (D0051). A copied database still holds the account's sealed Olist token. So the sandbox must be isolated in two independent ways:
1. Its Gateway runs with a new encryption keyring, so it cannot decrypt the copied tokens; the sandbox replaces the account tokens with fake tokens sealed by the sandbox key.
2. Its `GATEWAY_API_URL` and `GATEWAY_TOKEN_URL` point to a local fake Olist. The sandbox start script refuses to start when either URL does not resolve to a loopback or sandbox network address.

## Acceptance criteria

- [x] `mise run sandbox-up`: copies the pilot database (`pg_dump` from `olist-pilot_postgres_1`, read only) into a new PostgreSQL container, starts the fake Olist and a Gateway built from the current workspace, on host ports 18090, 18787, and 18788 by default. `mise run sandbox-down` removes all of it. `mise run sandbox-reset` restores the copy. All state lives under an ignored directory (`.agents/scratch/sandbox/` or a podman volume); nothing from the copy enters the repository, a log or a test fixture.
- [ ] The fake Olist (`internal/olistfake`, served by `cmd/olist-fake`) is driven by the pinned contract: it answers every GET from data seeded from the copied replica (`raw` and `detail` columns), with the contract's paging, filters it can support, and 404; it accepts every mutation, checks the body against the contract request schema (required fields, types, enums), applies it to its own state (create returns a new ID, update changes the record, delete removes it), and records each call. It also serves the OAuth token endpoint for the fake tokens. It answers 429 when asked to (a control endpoint), so retries can be tested.
- [x] The sandbox creates one Gateway credential with read and write grants for every operation of the sandbox account, and writes its token to a file under the ignored directory (never printed).
- [ ] `mise run sandbox-check`: an end-to-end script that calls the sandbox MCP: one `read` per entity, and each write tool with a valid body built from the contract, then reads the record back through `read` and checks the change in the replica. It prints one line per tool: tool, status, and the cause on failure. Write tools that 0099 has not landed yet are reported as `missing`, not as a failure of the script.
- [x] Guard tests: the start script exits non-zero with a non-loopback Olist URL; the fake refuses to start without its seed.
- [x] POSIX `sh` scripts with mise annotations (AGENTS.md). `mise run gate` green. Integration tests that use `internal/olistfake` are welcome but not required.

## Notes

- Read D0051, D0055, `internal/config/config.go` (`GATEWAY_API_URL`, `GATEWAY_TOKEN_URL`, keyring settings), `internal/keyring`, the pilot compose setup used by `~/.config/olist-mcp/bin/update-services` (read only; do not run it, and do not touch the pilot containers except the read-only `pg_dump`).
- The fake must never forward a request to a real host.
- Reuse what the integration tests already have for a fake Olist if it fits; do not keep two fakes with the same logic (move the shared part into `internal/olistfake`).
- No migration expected.

## Log

- 2026-11-30, coordinator: P0101-1 accepted as proposed. The fake serves fictional documents (fixed fictional bytes, the content type of the contract) for invoice IDs that exist in the seed; no document bytes come from real data (D0068 stays). Mark the proposal and its index line `accepted` in this change. Implement the whole issue now; choose reasonable defaults for any other question and record them here.

- The pinned contract has 232 operations, including 89 GETs. `olist-api olist-api-v3/operations/get_notas-idNota-comprovante.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`) defines a document GET. D0068 says its bytes are not stored in the replica. P0101-1 asks how the fake should answer it.
- `tests/mockolist/api.go:44` and `tests/mockolist/writes.go:20` show that the existing fake covers selected fictional routes and writes, not the complete contract. Those fixtures remain in the fictional integration suite.
- The fake uses `internal/catalog/catalog.go` and the verified local OpenAPI document together. The generated catalog supplies route and parameter matching. The document supplies request and response schemas. `internal/sync/parity_test.go:18` identifies the registry fields that map GETs to the replica.
- The default sandbox ports use the 18xxx range. The host already has listeners on 8090, 8787, and 8788.
- The fake accepts JSON and multipart requests with the pinned schemas. Its call history records only operation IDs and status codes. It uses `internal/replica/registry.go:18` for snapshot route bindings and `internal/replica/registry_f.go:48` for invoice and marker bindings. The order service enforces the contract detail fields in `internal/replica/orders.go:25`, which the fake projects before it returns a new or changed order.
- `internal/config/config.go:62` and `internal/config/proxy.go:58` supply the environment settings. The sandbox starts the Gateway with a new keyring and fixed loopback upstream URLs inside a Podman internal network. It mounts only the files each long-running container needs. No database port is published. It uses the first active account by slug by default. `SANDBOX_ACCOUNT` can select another non-disabled account.
- `internal/storage/oauth.go:149` and `internal/admin/credentials.go:99` supply the token and permission writes. The sandbox revokes copied credentials, clears copied sessions and OAuth tokens, and seals a new token pair for the selected account. The grant set covers every operation that the built Gateway can serve.
- The checker uses the protocol in `internal/mcp/transport_test.go:88` and the read discovery schema in `internal/query/read_schema.go:16`. Vocabulary names map tools to the pinned operations. The older write surface needs 12 legacy name mappings until 0099 lands. `olist-api operations/post_pedidos.md:1` and `operations/get_notas-idNota-comprovante.md:1` use pin `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`.
- Lifecycle checks on the pilot copy confirmed startup, reset, fake seed guard, both URL guards, an internal network, and a private credential file. Before 0099, the checker discovered 21 legacy writes and reported 122 missing writes. Quotes have no readable replica entity on this base. Some successful actions have no observable replica change. The checker reports these separately from HTTP failures.

- A temporary combined build with 0099 at `e7baad72` discovered all 143 writes. It passed all 30 read entities and verified 51 writes. The other 92 results include 15 upstream 404s, 26 writes without a matching readable replica record, 33 unchanged snapshots, and 18 read-back errors. This run preceded checker fixes for child snapshots, secondary response IDs, and delete read-back. The checker may verify more writes with those fixes and the parity issues in `dev`.
- The line rebased onto `dev` at `e9a6ee0e3c52`. Startup, reset and teardown passed on that base. The legacy check passed all 30 read entities and verified 9 writes. It found 12 read-back failures and 122 missing tools. Logs contain tool names, statuses and fixed causes only.
- The stock schema comes from `olist-api operations/post_estoque-idProduto.md:1` and `schemas/AtualizarProdutoEstoqueModelRequest.md:1` at the same pin. `internal/replica/catalogue_b.go:202` shows how the category tree stores its parent link. The seed uses that link to rebuild the tree.

- The coordinator accepted the sandbox as infrastructure and assigned the remaining work for criteria 2 and 4 to 0110. The port guard treats values with leading zeros as decimal. Reset checks port availability after it stops the owned pod.

## Follow-ups

- Issue 0110 covers full write verification after 0099 and the replica resources from 0102–0107 are available.

## Result

The sandbox lifecycle and MCP checker are available on `issue/0101-sandbox`. See [the sandbox instructions](../../../docs/sandbox.md).

The last combined run with 0099 verified 64 of 143 writes. Issue 0110 takes the remaining work for criteria 2 and 4. It covers fake state transitions for the 42 unchanged snapshots, fake invoice links, invoice XML, and shipping labels for the 15 HTTP 404 results, and replica read-back for the resources from 0102–0107. The run reported 21 missing read-back targets and one `data_not_ready` result.

The first combined run passed all 30 reads. The last combined run passed 29 reads and found that one retry kept the previous `isError` flag. The checker now clears the flag before it decodes the retry. The unit checks passed after the fix.

On `dev` at `e9a6ee0e3c52`, `mise run gate` ended with `gate: passed`. `mise run integration` passed in 328.217 seconds. The final teardown removed the sandbox pod, network, and copied state.
