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
- Status: accepted

**Context.** `orderBy` has no documented sort field or tie rule. Text matching, date boundaries and marker matching are unspecified. The list gives no timestamp for the `dataAtualizacao` filter. These rules affect fixed-filter grants.

**Options.** Infer the rules from field names, or keep these filters on read-through until the upstream rules are known. A full unfiltered scan gives the upstream order directly.

**Recommendation.** Page in observed upstream order. Apply exact numeric identifiers and enums in SQL. Keep the other filters on read-through until the rules are confirmed. Verify Olist's accepted date formats for overlapping incremental windows.

**Answer.** Accepted as recommended (coordinator; follows ARCH.md "a filter with no defined replica predicate is served read-through, or refused; never silently widened"). The replica answers only exact numeric identifiers and enums, in the observed upstream order. Text, date and marker filters and `orderBy` stay read-through until a live check on the pilot account confirms their rules and the accepted date formats; that check is recorded in `docs/status.md`. No new decision is needed.

### P0026-2: Define coverage for embedded order references

- Date: 2026-11-28
- Issue: 0026
- Author: agent-2
- Status: accepted

**Context.** The detail has `pagamento.formaRecebimento` and a documented detail route for that resource. Seller, carrier, freight mode, operation nature, e-commerce, payment medium and income and expense category lack standalone detail routes for the identities shown in the order. The carrier schema does not establish a link to contacts.

**Options.** Retain the embedded identities and fetch documented standalone details, or infer equivalents across resource schemas.

**Recommendation.** Retain embedded identities in separate account-scoped tables. Fetch documented details and refresh referenced contacts and products with their update filters. Keep the other resource routes on the live lane until their identity and list mappings are confirmed. Claim initial coverage for orders.

**Answer.** Accepted as recommended (coordinator). Embedded identities stay in their own account-scoped tables. Documented standalone details (for example `formaRecebimento`) are fetched; contacts and products refresh with their update filters. Resources whose identity or list mapping is not confirmed stay on the live lane, and nothing is inferred across schemas. Coverage is claimed for orders only. Each later resource issue maps its own references.

### P0034-1: Use the official Go SDK for MCP

- Date: 2026-11-27
- Issue: 0034
- Author: agent-3
- Status: accepted (D0053)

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

**Answer.** Accepted as D0053. Issue 0028 handles the integration risks listed here before it enables legacy sessions or SSE.

### P0030-1: Use pgBackRest for PostgreSQL recovery

- Date: 2026-11-27
- Issue: 0030
- Author: agent-1
- Status: accepted (D0054)

**Context.** Recovery after loss of the host requires a PostgreSQL 18 base backup, a continuous WAL archive, and access to the keys. The recovered cluster must contain both the ERP replica and the Gateway control data. PLAN sections 6 and 7 require two Compose services, independent recovery of the Gateway encryption keys, and a developer decision on retention, recovery targets and off-host storage. D0042 keeps PostgreSQL private. D0043 sets the Gateway secret interface. D0048 requires current stable releases with exact pins.

**Options.** pgBackRest encrypts the repository before upload and manages backup selection, WAL and expiry together. WAL-G also encrypts before upload and can keep its OpenPGP private key off the writer. It needs separate retention scheduling and explicit PostgreSQL recovery settings. Barman cloud commands support provider-side encryption. Barman with GPG adds a backup host and local staging. Native PostgreSQL tools require us to maintain the encryption, transport, retention and repository checks. See the version, license, artifact checksum, restore steps and upstream sources for each option. [Research notes](work/research/0030/backup-options.md)

**Recommendation.** Use pgBackRest 2.60.1 as checked on 2026-11-27. Recheck the release at implementation and pin the upstream source by SHA-256 and the deployment image by digest. Add the tool to the PostgreSQL image and use a host timer to run backups inside the existing service. Archive WAL directly over TLS to one encrypted off-host repository. Start with a weekly full and daily differential on other days. Check backup age, off-host WAL lag, and free space for pending WAL. A failed archive can delay recovery and fill PGDATA. Use pgBackRest expiry to preserve complete backup chains. Run the first restore drill before the real pilot and repeat quarterly and after material changes. [pgBackRest user guide](https://pgbackrest.org/user-guide.html) · [Configuration](https://pgbackrest.org/configuration.html)

**Gateway key recovery.** Keep the ordered Gateway keyring in a separately recoverable off-host secret vault with an emergency copy that survives loss of the VPS and its backup account. On a replacement host, mount the recovered list as `GATEWAY_ENCRYPTION_KEYS_FILE`. Preserve key IDs and keep old keys until all recoverable points that need them have expired. The first key seals new values and all keys can open values. The database stores ciphertext, nonces and key IDs. A database restore without the required keys cannot open those values. Storing the only keyring copy with the database backup couples access to the same failure and compromise. Keep the repository cipher passphrase and Gateway keyring as distinct secrets with distinct access grants. Include deployment and recovery instructions and the means to obtain storage credentials in the independent recovery material. [Gateway config](../internal/config/config.go) · [Keyring](../internal/keyring/keyring.go) · [Storage](../internal/storage/storage.go)

**Developer decisions before the pilot.**

| Question | Recommended default | Cost or constraint |
| --- | --- | --- |
| What retention and deletion requirements apply to replica and control data, including LGPD obligations? | Keep a rolling 30-day PITR window. Retain the earlier full backup and required WAL when its chain crosses the cutoff. | A weekly full schedule can retain about a week beyond the nominal boundary under normal operation, with longer retention if backups fail. Each extra week adds backup and WAL storage. Confirm whether a hard deletion deadline permits this. |
| How much committed data loss is acceptable after host loss (RPO)? | 15 minutes. Start with a 5-minute PostgreSQL `archive_timeout` and alert before 15 minutes of unarchived changes. | Forced WAL switches increase object requests and archive volume. The objective depends on healthy uploads and must be measured under peak load. |
| How long can the Gateway be unavailable after host loss (RTO)? | 4 hours from incident declaration to validated Gateway readiness, including access to keys and provisioning. | Measure the cold restore. Faster recovery can require more download capacity, additional compute, or a standby. Confirm operator coverage and how to handle any Olist reauthorization. |
| Which provider, region and account may hold the backups? | Private AWS S3 Standard bucket in a developer-approved region and a separate account. Give production scoped access to the repository and keep bucket administration separate. Use a separate recovery credential. | Pay for backup and WAL storage, requests and any restore transfer. A separate account adds access administration. Region, approved residency and actual cost remain open. |
| Who can recover the backup passphrase and who is the alternate? | Developer as primary and one named recovery operator as alternate. Store the generated repository passphrase in an off-host vault with an independent emergency copy. Give the PostgreSQL backup process access through a mounted secret. | Two custodians must maintain access and verify it in drills. The live pgBackRest process needs the passphrase to write the repository, so host compromise can expose it. WAL-G with public-key upload is an option if the developer requires the backup decryption key to stay off the VPS. |

**Answer.** Accepted as D0054 with the developer's answers: pgBackRest with the passphrase on the host, an S3-compatible provider other than AWS (to be named before the pilot), 90-day PITR, RPO 15 minutes, RTO 4 hours.

### P0029-1: Require a client key for mirror writes

- Date: 2026-11-28
- Issue: 0029
- Author: agent-2
- Status: accepted (D0055)

**Context.** The Gateway needs a stable identifier before it sends an Olist write. Its generated access-log request ID is different on each attempt. The pinned Olist contract has no client idempotency key for these routes.

**Options.** A header preserves the Olist request and response shapes. An optional header or a Gateway-generated ID lets a retry after a lost response reach Olist again.

**Recommendation.** Require one `Idempotency-Key` header with 1 to 128 ASCII letters, digits, hyphens, periods, or underscores. The client generates a unique value for each intended write. Scope it to the authenticated credential and selected account. Reuse it with the same method, target, parameters, content headers and body bytes to replay a completed result. Return 409 for a different request on the same key. Return 409 with `write_uncertain` when an intent has no safe result to replay. Keep the header inside the Gateway.

**Answer.** Accepted as D0055. The `409` body must say `write_uncertain` clearly, so a client does not treat it as a normal conflict.

### P0037-1: Keep overdue receivable filters on read-through

- Date: 2026-11-28
- Issue: 0037
- Author: agent-2
- Status: accepted (coordinator answer)

**Context.** The Olist v3 list operation and response schemas list `atrasadas` as a value. They do not specify the due-date boundary, time zone, or included states for the filter. The documented Brasília time applies to `dataAtualizacao`. It does not define the overdue rule. A collection partner uses this value as a fixed filter.

**Options.** Forward the exact filter to Olist, or add a replica predicate after Olist supplies the rule or the coordinator approves an authorized contract check. Matching the stored status string alone would omit records if Olist calculates overdue status at query time.

**Recommendation.** Keep `situacao=atrasadas` on read-through. Verify which states qualify, what happens on the due date, and which clock Olist uses before adding a replica predicate. Test those boundaries against the confirmed rule.

**Answer.** Accepted as recommended (coordinator; follows ARCH.md: a fixed filter with no defined replica predicate is served read-through, never widened). `situacao=atrasadas` stays read-through until one live check on the pilot account confirms which states qualify, the behavior on the due date and the clock Olist uses; the check is recorded in `docs/status.md`. Consequence: the collection partner's main query spends the account's read-through budget until then.

### P0039-1: Require a stable key for MCP writes

- Date: 2026-11-28
- Issue: 0039
- Author: agent-3
- Status: accepted (D0055)

**Context.** MCP retries can arrive with a different JSON-RPC ID or on a new connection. D0055 calls for a key per tool call. The Gateway needs to identify a retry even if the caller lost the first response.

**Options.** A fresh Gateway key allows duplicate writes after a lost response. A hash of the arguments would also merge separate writes with identical data.

**Recommendation.** Require an `idempotency_key` tool argument with the same format and scope as the mirror header. The host or agent generates one key for each intended write and sends the same key and arguments on retries. Use this as the implementation default.

**Answer.** Accepted. D0055 is corrected in place (it said the MCP tools make the key; that cannot protect a retry after a lost response). The tool description must tell the agent to reuse the key on a retry.

### P0041-1: Use Gitleaks to scan for secrets

- Date: 2026-11-28
- Issue: 0041
- Author: agent-3
- Status: accepted (D0056)

**Context.** The gate needs a secret scan that works on the files under review without sending their contents to a service.

**Options.** Gitleaks supplies secret rules and can scan a directory with no network access. A project-specific search would require us to maintain rules for many credential formats.

**Recommendation.** Pin Gitleaks to v8.30.1 (MIT, commit `83d9cd684c87d95d656c1458ef04895a7f1cbd8e`), the latest stable release checked. Set the version in mise and check release archive hashes in the lock file. Linux x64 SHA-256 is `551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb`. Linux arm64 SHA-256 is `e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080`. The gate runs the installed binary with `gitleaks dir --redact=100` against a snapshot of tracked files from the current working tree. Local secret files, scratch files and other workspaces stay outside the scan. Use the built-in rules. Replace a fixture if possible, or add a reviewed exception for its exact path, rule and fixture pattern. A finding or scanner error fails the gate. [Release and checksums](https://github.com/gitleaks/gitleaks/releases/tag/v8.30.1) · [License](https://github.com/gitleaks/gitleaks/blob/83d9cd684c87d95d656c1458ef04895a7f1cbd8e/LICENSE)

**Answer.** Accepted as D0056. Each exception names an exact path, rule and value, with a reason; no global allowlist and no path glob. The scan needs no network after the install, and `--redact=100` stays in the gate and every report.

### P0042-1: Use full scans for payables

- Date: 2026-11-28
- Issue: 0042
- Author: agent-2
- Status: accepted (coordinator answer)

**Context.** The pinned `GET /contas-pagar` contract has issue-date and due-date filters. It gives no update filter or update timestamp in the list or detail. An edit to an old bill can keep both dates and the list item the same.

**Options.** Run paged full scans with priority detail refresh. Keep payables on read-through until Olist supplies an update filter. Date-filtered sweeps can miss older edits and cannot establish deletion coverage.

**Recommendation.** Use the shared full-scan path and its two-scan deletion rule. Refresh details in priority order each cycle. Use the normal sync interval and budget, then measure the cost in the pilot. Add an overlapping update window only after confirmation of the filter and its time and boundary rules.

**Answer.** Accepted. The catalog confirms that the list has only issue-date and due-date filters, and ARCH.md already gives full scans to resources without an update filter, so no new decision is needed. Conditions: the normal sync lane and its cap; details fetched when the list item is new or changed, the rest in a rolling sweep in priority order inside the same budget; coverage never reports more than the sweep has checked; the worst-case revisit time is documented for the pilot to measure.

### P0044-1: Name the contact resource the same in the MCP and the dashboard

- Date: 2026-11-28
- Issue: 0044
- Author: agent-4
- Status: accepted (coordinator answer)

**Context.** Each synced resource now has one label, `replica.Resource.Label`: Orders, Receivables, Contacts, Products, Payables. Issue 0044 asks for the same label where the MCP names resources. The MCP agrees on orders and products. It says "customers" for the `contato` resource (`search_customers`, `count_customers`, `get_customer`), but these tools read every contact: the query has no type predicate, and payables also link to a contact. The permission editor shows the Portuguese tags of the Olist contract. A tool name is a client contract, so 0044 changed no MCP code.

**Options.** (1) Keep the tool names and say "contacts" in the three descriptions. (2) Rename the tools to `*_contacts` and take the words from `Label`. (3) Show "Customers" in the dashboard: wrong for the other contacts.

**Recommendation.** (2) before the first release, while no client depends on the names; else (1).

**Answer.** Accepted: option 2. Rename the three tools to `search_contacts`, `count_contacts` and `get_contact`, with words from `replica.Resource.Label`, before the first release. No client depends on the names yet. Issue 0046 does it.

### P0045-1: Reserve client capacity when sync runs

- Date: 2026-11-28
- Issue: 0045
- Author: agent-1
- Status: accepted (coordinator answer)

**Context.** D0057 limits the delay that sync can cause to one second. The current settings accept a burst of one and a concurrency of one. With one minute token, sync can use the only token for several seconds. With one slot, a sync request can hold it until the upstream timeout.

**Options.** Require at least two burst tokens and two slots when sync is active. Keep single-slot mode for client requests and disable sync in that mode. Or keep single-slot mode with a one-second timeout on sync requests and increase the shared read bucket by one token, which also changes the client burst.

**Recommendation.** Keep the configured limits. Require two burst tokens and two slots for background sync, with one of each reserved for clients. Show a clear configuration error when sync is active with either value set to one. Use the configured minute ceilings as the rates until Olist reports a limit. After that, take the minimum of the ceiling, the selected share of the reported limit, and the limit less the header reserve, with the current one-request probe floor.

**Answer.** Accepted as recommended. Background sync needs a burst of at least two and at least two slots; one token and one slot stay reserved for clients, and a configuration with either value at one is an error while sync is active. Before Olist reports a limit, the rate is `max(1, floor(ceiling × share))`. After a valid header, it is `max(1, min(ceiling, floor(limit × share), limit − reserve))`. Both rules live in one place in `internal/ratelimit`. Implemented in issue 0045 under D0057.

### P0049-1: Show and grant permissions by level and resource

- Date: 2026-11-28
- Issue: 0049
- Author: agent-4
- Status: accepted (developer and coordinator, after a live preview)

**Context.**

The catalog has 232 operations in 33 Olist tags ("resources"). A credential can get 88 reads, 18 writes and 3 deletes. 123 operations cannot be granted. Only `Pedidos` and `Orcamentos` have writes or deletes that can be granted.

Problems, measured on the demo with all 109 grantable operations on one account:

- The editor is 20,845 px high at 1440 px and 24,317 px at 390 px. A new empty editor is 2,189 px and 2,549 px.
- The credential dialog prints 109 lines (3,308 px at 1440 px). It marks no write and no delete, and it shows no Olist `403`.
- All reads need 88 clicks, plus the clicks that open the 33 groups.

Problems found in the code (read, not run):

- A save with several accounts replaces the grants of each one (`internal/storage/credentials.go`, `SetCredentialAccountPermissions`). It can remove a fixed filter of an account that the editor did not load, and thus widen the access. No message says so.
- A stored grant that is not in the catalog, or that cannot be granted any more, has no checkbox. A save removes it with no message.

Mockups are in `.agents/scratch/0049/mock/` of workspace `agent-4` (HTML in this directory, screenshots in `shots/`, file name `<option>-<width>-<theme>.png`). They use the real catalog, theme and component classes, with fictional data. They are static: they do not show behavior. Screens of today are in `.agents/scratch/0049/before/`. Heights below are for the mockup scenario: two accounts with all reads, 4 writes, 1 delete and 1 fixed filter, and one account with 3 reads.

**Options: (a) read view in the credential dialog.**

| | R1 matrix (`read-1-matrix`) | R2 summary first (`read-2-summary`) | R3 resources by accounts (`read-3-grid`) |
| --- | --- | --- | --- |
| Shape | One table for each set of equal access: resource by Read, Write, Delete, with counts | One block for each set of equal access: rows Read, Write, Delete, Filters | One table: resources are rows, accounts are columns |
| Height at 1440 / 390 px | 2,098 / 2,488 px | 1,272 / 1,552 px | 1,777 / 1,979 px |
| Good | Shows the level of each resource | Answers "what can it change?" first, with the operation names. Short for broad access | Compares accounts |
| Bad | Up to 33 rows for each block. Does not name writes. Most Write and Delete cells are empty | The detail of reads is one click away | Many accounts scroll sideways, also on a phone, which breaks a dashboard rule. Needs a wider dialog. Does not name writes |

**Options: (b) grant flow in the editor.**

| | G1 two zones (`grant-1-zones`) | G2 one matrix (`grant-2-matrix`) | G3 presets and levels (`grant-3-levels`) |
| --- | --- | --- | --- |
| Shape | Zone "Read": one row for each resource. Zone "Change data": only resources with writes, Write and Delete apart | Resource by Read, Write, Delete. "All" button on each column | Three presets, then None, Read, Write or Custom for each resource, Delete apart |
| Height at 1440 / 390 px, all rows closed | 1,644 / 3,073 px | 2,105 / 2,530 px | 2,562 / 4,815 px |
| Clicks for all reads | 1, then Save | 1, then Save | 1, then Save |
| Good | Writes are physically apart from reads. No empty cells. Two columns of reads from 1024 px | Compact on a phone. One place for each resource | Fast for the three common cases |
| Bad | `Pedidos` and `Orcamentos` appear in both zones. The write zone is below the reads | 62 of 99 cells are empty. The "All" buttons of Write and Delete are side by side with the same label. Small targets at 390 px | "Custom" hides what is granted. Presets are a second concept that must follow the catalog. New segmented component |

**Recommendation: R2 with G1, and one confirmation (`grant-confirm`).**

Read view (R2):

```text
Central Warehouse, East Depot            [Edit]
 Read    Everything · 88 of 88 reads
 Write   4 of 18   Pedidos: Criar pedido · ...
 Delete  1 of 3    Orcamentos: Excluir orçamento
 Filters Listar contas a receber  situacao=atrasadas
 Olist denied "Criar pedido" on East Depot on 2026-11-27 ...
 > All granted operations, by resource
```

- Accounts with equal operations and filters share one block.
- Writes and deletes always show by name. A resource with all its writes (more than 3) shows "all N".
- A partial read grant shows the operation names up to 8 operations. Above 8, it shows each resource with its count (not in the mockup).
- Fixed filters, the filter warning, Olist denials (for each account) and grants that are not in the catalog are always visible. Equal filter warnings show once (the mockup repeats one).
- `Edit` opens the editor with the accounts of the block selected. The editor of one account keeps "Remove access". Phase 2 keeps a way from each account of a block to that editor.

Grant flow (G1):

```text
Accounts  [Select all] [Copy access from v]   [x] Central  [x] East  [ ] Riverside
Read 88 of 88                              [All reads] [No reads]
 [x] Caixa 2 of 2 >            [-] Contas a receber 3 of 4 >
Change data              [All writes (18)] [All deletes (3)] [No changes]
 > Orcamentos            [-] Write 1 of 5     [-] Delete 1 of 2
 > Pedidos  Denied       [-] Write 3 of 13    [ ] Delete 0 of 1
On 2 accounts: 88 reads · 4 writes · 1 delete · 1 filter     [Cancel] [Save access]
```

- Bulk: all reads, all writes, all deletes, one resource (the box in its row: a mixed box selects all, a full box selects none), and several accounts (checkboxes, "Select all accounts", "Copy access from", which loads the operations and filters of one account into the form). "All reads" never selects a write or a delete. "All writes" never selects a delete.
- "Select all accounts" selects the accounts of today. A later account gets nothing.
- An open row shows the operations as today, with routes, fixed filters, Olist denials, and each unsupported operation with its reason. A resource with a denial, a filter error or a fixed filter value starts open, as today.
- Delete controls use the destructive tone.
- Bulk actions never change a filter value. If a row is cleared and keeps a filter value, the present error stops the save.
- Nothing saves before "Save access". Auto-save is not safe for permissions.
- The save bar stays at the bottom from 640 px up. On a phone it is at the end of the form.

Confirmation. The save opens a dialog, with focus on Cancel, that lists for each account what the save does, when it does one of these:

1. adds a write or a delete;
2. removes or changes a fixed filter of an operation that stays granted;
3. replaces the grants of an account that the editor did not load;
4. removes a stored grant that is not in the catalog or cannot be granted any more.

The list includes removed grants and new routes that a filter does not limit. All other saves are immediate, for example a save that only adds reads. The live filter warning of the editor stays. Rule 1 comes from the issue; rules 2 to 4 are new.

New operations in a later Olist contract. A grant stays a list of operation IDs, and the policy refuses all others. Thus a new operation is never granted by itself. "Everything" becomes "88 of 90 reads", the resource box becomes mixed, and "All reads" adds the new reads. The Gateway cannot say "new" or "left out": it does not store the catalog of the save. A removed operation shows in the read view, and rule 4 lists it before a save removes it. Rejected: a stored rule "all reads, also later ones". It changes D0041 and the policy, and grants access that no operator saw.

Layouts. The dialog is 672 px at most and one column from 390 px; the fact labels stay in a 4 rem column. The editor stays a `WideFormPage` (1024 px, from the left edge): one column of resources on a phone, two from 1024 px. Mockups at 390, 1440 and 2560 px have no horizontal page scroll.

Implementation, inside the decided design. No change to storage, schema, `internal/policy` or `internal/catalog`.

- `internal/admin`: the level of an operation, the summary by resource, the bulk selection of a draft, and the plan of a save (difference from the stored grants). `Grant` refuses a plan that needs confirmation and does not carry the digest of that plan. If the grants change, the digest changes and the dialog opens again. The check runs before the storage transaction, so it does not detect a change in that short window; to close it needs a storage change.
- `internal/web`: server-rendered tri-state buttons (`role="checkbox"`, `aria-checked="mixed"`), which submit the form with the chosen bulk action. The server patches the form with Datastar; without scripts it renders the page again, and does not save. No new client script. Open rows stay open (`data-preserve-attr`).
- The demo seed, tests and the README line on grants change with it.

Design references: `dashboard-ui impeccable/skill/reference/critique-rubric.md:349-350` (batch where natural, no confirmation for low-risk actions), `:66` (group long choices) and `clarify.md:65` (progressive disclosure), all at `2fc5e145`.

Choose:

1. R2 with G1, or another pair.
2. Confirmation rules 2 to 4, beyond rule 1. Recommended: yes.
3. "All writes" without deletes, and a separate "All deletes". Recommended: yes.
4. "Copy access from" in this issue. Recommended: yes. It can be left out with no effect on the rest.

**Answer (coordinator).** Option 1; forward edges of a duplicated target are named from their columns; recorded as D0073 by the coordinator.

**Answer.** Accepted: R2 with G1 and the confirmation, with all four recommendations (the extra confirmation cases, "All writes" apart from "All deletes", "Copy access from" in 0049). The developer tested a live build on a preview demo and asked for these changes, all in 0049: the editor opens inside the credential dialog (D0059); the dialog is 1024 px wide and its height follows the content; less text, with writes shown as counts per resource and names in Details (deletes stay named in the confirmation); one colour rule for tags and notices (`dashboard-ui` skill); centred tabs and editor; `Add access` and `Revoke…` side by side at the end of the status row. The confirmation reuses the 0050 filter revision check; only fixed-filter changes are atomic with the save.

### P0054-1: Replace dashboard scripts with Datastar and native forms

- Date: 2026-11-29
- Issue: 0054
- Author: agent-1
- Status: accepted (coordinator answer)

**Context.** D0060 uses Datastar as the dashboard's only JavaScript. The three scripts cover theme choice, field validation, protection of changed forms, and token copy. Phase 1 tested replacements with the pinned Datastar 1.0.5 bundle on the demo at port 8819.

**Options.**

| Script | Current behavior | Replacement and cost |
|---|---|---|
| `theme.js` | A click on any part of a choice sets Light, Dark or System immediately. It writes `gateway_theme` for one year with `Path=/`, `SameSite=Lax` and `Secure` on HTTPS. System deletes the cookie. The script updates `<html data-theme>`, sets `aria-pressed` on both button groups and closes the phone menu. CSS changes the phone icon, follows the device live in System, and applies the palette. Go renders the cookie choice, both pressed states and the color-scheme meta tag before the first paint. | Signed-in pages can use a Datastar click expression for the same operations and update the meta tag for the current document. The action makes zero requests. The sign-in CSP blocks Datastar's expression compiler. A native CSRF-protected POST with the existing sign-in token can write the same cookie and redirect back with the validated `next` value. The response paints the selected palette from its first byte. This works with scripts off. It costs one POST and one GET, reloads the page and clears typed sign-in values. The old script can also change the choice on a signed-out 404. The prototype covers sign-in only on pages with the strict CSP. Phase 2 needs the native control on the signed-out 404 too if it retains that control. |
| `form.js`, field validation | On submit, before Datastar sends the form, the script checks missing or whitespace-only required fields and `pattern` mismatch. It marks all failing inputs, shows problem text and style in the note, sets `aria-invalid` and `aria-describedby`, and focuses the first failing input in document order. When typing fixes a field, it restores the hint, hides an empty note, and removes the error state. The callers are Add account, account rename, Olist credential edit, request budget and Add credential. Rate, permissions and sign-in already have their own server checks. | **Datastar signals.** Use native `validity` and the existing messages. Keep errors by field in a local signal and use `data-text` and `data-attr` for the notes and ARIA state. Keep values in the inputs, including the secret. This preserves quick correction and adds client state and expressions to maintain. **Server only.** Keep `novalidate`, ordinary form actions and `postForm` or `dialogPost`. `finishForm` and `showAgain` replace the rejected form in place from the same template. The server focuses the first error it returns and preserves non-secret values. It discards the submitted client secret and shows the existing re-entry note. The error stays until the next response in the prototype. Plain POST keeps the current HTTP 400 page. Native validation alone would give the browser's first constraint error and browser text. It would lose the dashboard's inline notes and whitespace check. |
| `form.js`, changed forms | An input event marks a tracked form dirty. Server-rendered drafts can start dirty. A valid submit clears the mark. The script guards terminal navigation through `beforeunload`, a dialog's Escape and backdrop, and its controls with `data-leaves`. `navigate.go` already checks tab and link navigation and Back or Forward. The live callers are Add account, request budget and permissions. Permission checks and confirmation retain drafts with their existing attributes and server state. | Keep `data-warn-unsaved` and `data-dirty`. A Datastar input listener marks the form. Clear the mark on the saved form at submission, after any client check. Use capture on clicks and native `cancel` so that dismissal can stop a dialog close or editor swap before its action runs. Attach `beforeunload` to the window and reuse the existing navigation checks. A rejected Add account draft should render dirty, as budget and permissions already can. This preserves the guard on modern browsers. Browser prompts depend on user activation and browser support. Preserve the marks on permission check buttons and in stacked dialogs. |
| `copy.js` | On the one-time token panel, the script resolves the target by ID, trims its text and writes it to the clipboard. It announces success in the status region. When the API is absent or the write fails, it selects the token and gives the keyboard shortcut. The button already gets focus from Datastar and the token is selectable. | Use one Datastar click expression and a local status signal. Read the token directly from the DOM and keep the existing live region and manual selection. The expression makes no request. On browsers without Datastar, the selectable token still permits manual copy. The old script can offer automatic copy on some of those browsers. |

**Prototype evidence.** The two Chromium reports and the patch are in the `agent-1` workspace under `.agents/scratch/0054/`.

- `report-themes.json` and `canvas-*.png` cover first paint on sign-in and Accounts at 390 and 1440 px. In all 24 combinations of page, width, saved choice and device preference, the canvas with CSS and Datastar blocked matched the effective theme. The RGB samples were `(255, 255, 255)` in Light and `(18, 18, 18)` in Dark. Go rendered both pressed states before either asset could run. With 175 ms added latency, all 75 screen frames sampled during Accounts → Credentials stayed in the correct palette. Header geometry stayed fixed at the top, and no stylesheet or Datastar bundle was requested on the tab change. Chromium reported a favicon request. The probe also switched themes and reloaded at 390, 639, 640, 1024, 1440, 1920 and 2560 px. System followed a live device change. On sign-in, the native control worked at 390 px with JavaScript disabled and retained `/credentials` as the destination.
- `report-forms-guard-copy.json` and `form-*.png` cover Add account at 390 px in Dark and 1440 px in Light. The attempt had a blank name, an invalid slug, a blank client ID and a typed fictional secret. Signals marked three fields, focused the name and made zero requests on each of two invalid submissions. Correcting the name retired that note during typing. Server-only used one POST per attempt, kept the document and the slug text, focused the slug first and the name after the slug was corrected, and cleared the secret on the first response. The server returned one error at a time in its validation order. This was a loopback demo, so it does not measure production request latency.
- At 390 px in Dark, Escape, a backdrop click and Close each asked before closing a dirty budget dialog. Dismissal stayed in the dialog, and acceptance on Close left it. The probe also dismissed a tab change and a native reload with a dirty Add account form. The existing permission and history paths were read in `editor.go`, `permissions.go` and `navigate.go`. The probe did not walk every permission or history action.
- `copy-1440.png` and `copy-390.png` mask the fictional token. The probe activated Copy token by keyboard from its initial focus. Chromium copied the exact trimmed text on loopback at 1440 px in Light. On plain HTTP at `dashboard.test`, the clipboard API was absent at 390 px in Dark, the token was selected and the status gave the shortcut. The same failure branch handles a rejected clipboard promise, which the probe did not force. HTTPS cookie behavior and older browsers were checked in source only.

**Recommendation.** Remove all three scripts. Use Datastar for instant signed-in theme choice and the CSRF-protected native form for sign-in and other strict-CSP views that offer theme choice. Retain the server-rendered first paint. Use server-only in-place validation and keep the dirty-form guard in Datastar. This reuses the existing validation and patch path. The cost is one round trip per invalid submission, one field error at a time and secret re-entry after a rejection. Use the Datastar copy action with its existing selection fallback. Use the new add-form dialogs from issue 0055 when checking the implementation.

**Answer (coordinator).** Option 1; forward edges of a duplicated target are named from their columns; recorded as D0073 by the coordinator.

1. theme.js: Datastar click on signed-in pages. CSRF-protected native POST on sign-in and on every other strict-CSP view that offers the theme control (signed-out 404 included, if it keeps the control). The server-rendered first paint stays.
2. form.js validation: server only, in place. Two changes to your prototype:
   a. The server returns all field errors of one attempt at once, not one at a time. One shared validation collects the errors; do not duplicate rules.
   b. A rejected attempt must not clear what the operator typed, the secret included. Patch the notes, ARIA state and focus, not the input values. The server still never echoes a secret back. A plain POST without scripts keeps the current full-page answer (there the secret is re-entered, as today).
3. form.js unsaved-changes guard: Datastar, as you proposed. Keep the existing permission and stacked-dialog marks.
4. copy.js: Datastar click with the selection fallback, as you proposed.

Remove all three scripts. No new script of our own (D0060).

### P0064-1: Document storage and freshness

- Date: 2026-11-29
- Issue: 0064
- Author: agent-3
- Status: accepted, changed (developer, 2026-11-29)

**Context.** The backup S3 client is pgBackRest in the PostgreSQL container, not a Go client available to the Gateway. `go.mod` has no S3 client. The documented DANFE operation has `format` and `layout` parameters but specifies no response validator or change notification. An indefinitely cached response cannot detect an external rewrite without another source check. The requested cache key must also distinguish layouts. The future typed query surface in issue 0060 is not yet present, so the document URL field needs a defined integration point.

**Options.** Add a maintained S3 client dependency and configure separate document credentials and a prefix or bucket; or implement and maintain S3 signing in the Gateway. For freshness, revalidate against a verified Olist validator or a reliable invoice change signal if one exists; otherwise fetch the document on each request, or accept a bounded stale interval. For MCP, define the URL field in the invoice descriptor when that descriptor exists, or add a separate document tool now.

**Recommendation.** Approve a maintained S3 client after a dependency review, with separate least-privilege credentials and an isolated document prefix. Include account, invoice ID, format and layout in the key. First verify a reliable change signal; if none exists, decide explicitly between fetching on every request and bounded staleness. Add the URL field with the future invoice descriptor rather than creating a competing read surface.

**Answer.** The developer chose: no document cache now, and no S3 client. The Gateway proxies the document from Olist on each request, with a size limit, the content-type allowlist, a fetch timeout, the parent-module policy and one access-log row per request. Every documented query parameter (`format`, `layout`) is passed through. The MCP URL field is added with the invoice descriptor in 0060, not now. A cache is a later issue, only if Olist rate limits require it.

### P0059-1: Keep current MCP labels while adding English labels

- Date: 2026-11-29
- Issue: 0059
- Author: agent-2
- Status: refused (coordinator, 2026-11-29)

**Context.** Issue 0059 requires English labels in `internal/labels` and no change to MCP behavior. `internal/mcp/result.go` calls `labels.Lookup`, `labels.Default().Fields` and `SchemaFields` to replace codes in responses. Those lookups currently return Portuguese labels. Translating the current catalog changes those responses. Four documented enums also lack labels in the catalog and adding them changes those responses where they are used.

**Options.** Keep the current label catalog for the existing MCP and add a separate English catalog for the future surface; or translate the current catalog now and accept the MCP response change; or move translation to the later surface issue.

**Recommendation.** Keep the current MCP output until the surface migration. Add a separate, reviewed English catalog with an explicit API, then remove the old catalog when the MCP moves to the new surface. This preserves the current contract but temporarily retains two representations.

**Answer.** Refused. A second catalog duplicates the label data (AGENTS.md: no duplicate definitions). Translate the existing catalog in place and add the four missing enum labels. The MCP label output changes to English: this is D0063 applied, and the only consumer is `internal/mcp/result.go`. Accept that change and update `internal/mcp` tests that assert a Portuguese label. The rest of the no-behaviour-change criterion holds: the vocabulary is not consumed yet, and field names, routes and the replica do not change.

### P0070-1: One naming pass before the replica parity issues

- Date: 2026-11-30
- Issue: 0070
- Author: agent-3
- Status: accepted (coordinator, 2026-11-29)

**Context.** `docs/replica-parity.md` lists 41 resources, about 25 of them with no replica table today. Every issue that builds one must add reviewed rows to `internal/vocabulary/overrides.tsv` (a field row, a relation row, a resource row) and must choose a table name. The vocabulary names upstream paths, not tables: it has `orders/items` and `products/variants`, and no row that says `order_items` or `product_variants`. 0063 has now renamed the existing tables to English (`internal/storage/migrations/023_english_replica_identifiers.sql:2`), so a child table created next would take a name that only its own migration records: `order_items` is the single precedent (`internal/storage/migrations/023_english_replica_identifiers.sql:17`). Ten agents editing one 970-line override file at the same time produce a conflict on every rebase.

**Options.** Let each data issue add its own vocabulary rows and choose its own table names; or do one naming pass first (the coordinator or one agent), which adds every resource, relation and field row the parity work needs and writes the table-name convention down (plural, English, `_items` and `_scan` suffixes), and let the data issues only use those names.

**Recommendation.** The one naming pass, as its own issue before group A of section 4. It is one file, one review, and it makes every later issue a mechanical use of a decided name. It also answers open questions 7 and 8 of `docs/replica-parity.md` (the CRM table names and `ecommerce`) in one place instead of four.

**Answer.** Accepted (coordinator, 2026-11-29). One naming pass runs now as issue 0075, before the data groups. The open questions of `docs/replica-parity.md` section 5 are answered in D0069.

### P0060-1: Verify the inputs before the MCP read cutover

- Date: 2026-11-29
- Issue: 0060
- Author: agent-2
- Status: accepted (coordinator, 2026-11-29)

**Context.** A known-ID order load stores the detail and its links but leaves the typed number, status, origin, value and creation date to the list loader. A later list write can change those columns and update `synced_at` without refreshing the detail. A cold typed query cannot use these columns as proof of the same answer it gets after a full sync. D0065 also requires migration of credential grants. The current store grants operations and attaches different fixed filters to them. Module migration needs changes to credential storage and administration that are outside the 0060 scope.

**Options.** Expand 0060 to include ingestion, grant migration and administration. Or give each prerequisite its own verification step before the MCP cutover.

**Recommendation.** Use 0063 and 0069 first. Add a replica step that proves typed parity after list and known-ID loads, records detail freshness independently of list updates, and verifies the required access paths. Add a grant step that proves migration preserves or reduces old rights, including fixed filters. Continue the pure compiler against the descriptor interface. Publish the tool and remove the legacy evaluators after the runner passes parity and isolation tests.

**Answer.** Accepted, as recommended. 0060 ends at the descriptors and the pure compiler (no cutover): finish them, the issue status `done` with this scope, and report. The two prerequisites become their own issues: 0071 (typed parity and detail freshness for every replicated resource, after the sync registry 0069) and 0073 (operation grants and fixed filters migrate to module grants, D0065). The MCP tool, the cutover and the removal of the old evaluators are issue 0074, after 0060, 0071 and 0073.

### P0073-1: Confirm the module for contract tags without a matching permission name

- Date: 2026-11-29
- Issue: 0073
- Author: agent-5
- Status: accepted with a change (coordinator, 2026-11-29)

**Context.** D0065 lists 28 permissions. The pinned OpenAPI contract has 33 tags and declares only bearer authentication. The Olist help page confirms module permissions but does not map operations to modules. These sources do not confirm which permission covers seven tags with different names or overlapping meanings.

**Recommendation.** Review these assignments before merge. Map `Categorias de receita e despesa` and `Contas Financeiras` to Cash, `Contas Bancárias` to Bank statements, `Grupos de Tags` to CRM, `Meios de recebimento` to Receiving methods, `Tags de Produtos` to Products, and `Vendedores` to Users. A pilot application with one enabled module at a time can confirm the uncertain assignments. Use the pinned paths and an authorized account for that check.

**Answer.** Accepted with one change: `Grupos de Tags` goes to Products, the same module as `Tags de Produtos` (a tag group exists only to group those tags). The other six stay as proposed. Mark these seven assignments `unverified` in the reviewed module map, so a later live check can find them, and list them in `docs/status.md` as a manual step: confirm each with a pilot application that has one module enabled (developer, authorized account). Until then the map is used as written; a wrong assignment is fixed in data only.

### P0083-1: Name the link table for the contact types of a contact

- Date: 2026-11-29
- Issue: 0083
- Author: agent-8
- Status: open

**Context.** The contact detail returns `tipos` as an array (`ObterContatoModelResponse.md:62`, `TipoContatoModel`: `id` and `descricao`), and a contact can have several types. The naming pass reviewed one relation for it: `relation contatos "tipos" contact_type contact_types` (`internal/vocabulary/overrides.tsv`), which yields the single column `contacts.contact_type_id` and cannot hold more than one type. A link table cannot be named under the current rule: a `table` row for a child of `contacts` sourced from `tipos` holds the key `contatos/tipos`, which `table - "contatos/tipos" contact_types` already owns, and `internal/vocabulary/parity_test.go` stops on that collision ("sources %q and %q both map to table"). Storing one type and dropping the rest is wrong data, not a simplification.

**Options.** (1) Give the link table its own source key, for example `table contatos "tipos[]" contact_contact_types`, so that the route table `contact_types` and the link table have different keys. (2) Keep the type list as data in `raw` and drop the reviewed relation, with the column removed from the parity target. (3) Store a single type in `contacts.contact_type_id` and accept that a contact with several types loses all but one.

**Recommendation.** Option 1, with the table named `contact_types_of_contact` or `contact_contact_types` (the coordinator decides the name) and one row per type: `account_id`, `contact_id`, `olist_id`, `ordinal`, `raw`, `revision`. It keeps every value, gives the relation a real foreign key, and follows the child-table rule of D0069. The link table would add `contact_people`-style rows from the contact detail.

**Answer (coordinator).** Option 1; forward edges of a duplicated target are named from their columns; recorded as D0073 by the coordinator.

### P0085-1: Keep the complete list available during a full sweep

- Date: 2026-11-29
- Issue: 0085
- Author: agent-6
- Status: decided by coordinator

**Context.** `Resource.StartSweep` replaces the scan revision and clears `ready` before page one. `Resource.setPosition` then moves rows to the new revision one page at a time. Earlier scheduling cannot keep reads available during a full sweep. Leaving `ready` set would let reads use partial data.

**Options.** Save full-sweep pages with their revisions in a durable staging table and apply them with the current store functions in one transaction at completion. This uses one additional table and holds write locks for the publication transaction. Or store two generations of list data in resource-specific tables and publish with a generation pointer. This changes the model and migrations for all synced resources.

**Recommendation.** Use shared durable staging for full sweeps. Save each page and its checkpoint together. At completion, apply the staged pages, reconcile the sweep, publish coverage, and remove staging in one transaction. Keep the existing complete generation until publication. Measure publication time with a representative large account before adoption.

**Answer (decided by coordinator, recorded as D0072).** Keep full-sweep continuity in issue 0085. A row written by a running sweep is a newer valid observation, and tombstones need two complete sweeps. The last complete list and newer writes therefore still cover a read ordered by account and Olist ID. Keep the last complete generation and its observation time visible in coverage until the next complete list publishes them in one transaction. The typed MCP cursor keeps its generation until publication. The HTTP mirror may read through while upstream list positions are unavailable. Use the current replica tables and a generation in the coverage row.

### P0091-1: Allow one read to select all invoice fields

- Date: 2026-11-29
- Issue: 0091
- Author: agent-6
- Status: refused (coordinator)

**Context.** The merged invoice table exposes 90 fields. The D0066 limit counts one node for the root and one for each field, so one query can select at most 79 invoice fields. The parity test reads all 90 fields in two requests. A single request for all fields is an acceptance criterion of issue 0091.

**Options.** Keep the 80-node budget and read wide entities in batches. Increase the budget to 128 nodes and keep the existing depth, row, time and output limits.

**Recommendation.** Keep the existing budget until the coordinator measures the effect of a higher limit on wide relation queries. Permit more projection fields only if that change meets the same execution bounds.

**Answer (coordinator).** Keep the 80-node budget in D0066. The integration test meets the all-fields criterion with two requests for invoices. Wide entities can use more than one request.

### P0087-1: One relation to the parent when a child names the parent twice

- Date: 2026-11-29
- Issue: 0087
- Author: agent-3
- Status: accepted (coordinator)

**Context.** A kit line and a production line name two products: the product that carries the list (`parent_product_id`) and the component (`product_id`). Both columns are foreign keys to `replica.products`, and D0067 wants both as declared relations. The read model of D0091 turns every declared relation whose target is the child's parent into a collection edge of that parent (`internal/query/read_model.go`, `owned`), and names the edge from the vocabulary. With two relations to `products`, the parent gets two collection edges with the same name, and `readModel.validate` rejects the duplicate descriptor "kit_items" / "manufacturing". The model also names both direct edges with the one reviewed relation name of the pair (`product`), so the two edges cannot be told apart there either.

**Options.** (1) Relax the derivation: create the owned collection edge only for the relation that is the parent column (the first relation whose target is the parent, or a new `ResourceSpec` accessor), and keep both foreign keys and both edges. (2) Keep two relation names for the pair in the vocabulary, which the inventory cannot hold because the contract documents one field. (3) Store the component as a plain number without a foreign key, as this issue does now: the component keeps a reference row in `products`, the Olist ID is a typed column, and the line has no join to the component.

**Recommendation.** Option 1. It keeps the documented relation, and the fix is one condition in the derivation rather than a table-wide concession. The temporary option 3 of this issue stored the component as a plain number; this proposal restores both foreign keys.

**Answer (coordinator).** Option 1; forward edges of a duplicated target are named from their columns; recorded as D0073 by the coordinator.

### P0101-1: Fake responses for documents absent from the replica

- Date: 2026-11-29
- Issue: 0101
- Author: agent-3
- Status: accepted

**Context.** Issue 0101 requires every GET response to come from copied replica `raw` and `detail` data. The contract includes `GET /notas/{idNota}/comprovante` with PDF, HTML and PNG responses. D0068 says document bytes never enter the replica. A replica copy cannot supply those responses.

**Options.** Return synthetic documents for known invoice IDs; return a documented unavailable response for document requests; or supply document fixtures from another source. Only the first option can exercise a successful document request without real document data.

**Recommendation.** Return clearly fictional documents in the requested format for known invoice IDs, and use copied replica data for the other supported GETs. Keep the fake disconnected from Olist. Document that this tests the transport, not document content parity.

**Answer (coordinator).** Return fixed fictional document bytes in the requested format for invoice IDs in the seed. D0068 still applies.

### P0100-1: Use completed detail observations on list reads

- Date: 2026-11-30
- Issue: 0100
- Author: agent-2
- Status: open

**Context.** D0072 keeps the last complete list usable during a sweep. Detail checks can take longer than the list interval, so the age check can block a list that uses completed detail fields or owned collections.

**Decision from review.** Use presence and pending state to prove each detail observation on a list read. Apply the same rule to detail fields and owned collections. Write an owned collection in the parent's detail transaction. When the parent payload changes, set `detail_pending` so a list waits for the new observation. A reference include proves the foreign key from the observation that writes it. A list-written key uses the list observation. The registry records the source property so a test can check the list response in the pinned contract. A detail-written key requires completed detail. Keys on owned rows are established when those rows are stored. The target proves its own observations.

A collection with a separate fetch must have a completed fetch within the interval of its sync stage. For receivable and payable receipts, the parent detail refresh policy sets this interval at one hour. Use the resource interval when the stage has no separate interval. Known-ID reads retain their existing age limits and load on demand.

**Architecture amendment.** Update the coverage rule at `ARCH.md:119` to distinguish list completion checks, separately fetched collections, and known-ID detail age. Keep the existing list generation for paging.

### P0102-1: The read tool schema grows with the replica registry

- Date: 2026-11-30
- Issue: 0102
- Author: agent-4
- Status: open

**Context.** The `read` tool serves one input schema per credential, cut by its module grants (`TypedReader.ReadSchema`, `internal/query/read_schema.go`). The schema holds one branch of a `oneOf` and one set of definitions per entity, so it grows by about 3.5 KB for each entity the registry gains. A credential that holds every module now receives 155 916 bytes (measured on this line with 44 entities; the orders-only credential receives 10 539 bytes). The stock group took it past the 145 KB bound that the MCP integration test used when it read the answer, and it broke `TestGatewayMCP`, `TestMCPReadParity` and `TestGatewayMCPWrites` until this line raised that bound to 256 KB. The five parity groups that run in parallel add about ten more entities, so the bound will be reached again, and every MCP host loads this schema into the model context at session start.

**Options.** (1) Keep the current shape and raise the bound as the registry grows: no code change, but the schema reaches roughly 200 KB and the context cost of every session grows with it. (2) Keep the `oneOf` but move the per-entity definitions behind one shared generic shape, so an entity is selected by name and its fields are described once: the schema stops growing linearly with the number of entities, at the cost of a weaker per-entity description in the tool input. (3) Serve the schema of one entity on demand (a second tool or a `tools/list` page), so the host loads only what a session uses: the smallest schema, at the cost of a discovery round trip.

**Recommendation.** Option 3 if the MCP host supports a page, otherwise option 2. Both keep the D0065 rule that an ungranted name does not exist, and neither needs the entities to be described in one document. Option 1 alone leaves the growth without a bound.

**Answer.** Written by the coordinator.

### P0115-1: Discover MCP argument schemas on demand

- Date: 2026-11-30
- Issue: 0115
- Author: agent-6
- Status: accepted (D0077)

**Context.** A local `tools/list` with two fictional accounts and all module capabilities returns 360,039 bytes. The read tool uses 145,133 bytes across 30 root entities. Include definitions use about 79,897 bytes, field choices 16,746 bytes, and predicates 16,693 bytes. The 143 write tools use 214,691 bytes, of which 125,837 bytes are body schemas and their definitions.

**Options.** (1) Deduplicate identical `$defs`. Clients retain schema validation and autocomplete. The list still grows with each entity and each write. (2) Publish a compact read schema with an entity enum and shared argument shapes. Add a read-only `describe` tool that returns the full, grant-filtered schema for one entity, including its permitted paths. Keep full write schemas in the list. (3) Extend option 2 to writes. Keep each tool name, description, annotations and required argument names in the list. Return the full input schema for one granted write tool on request. MCP resources could carry these schemas, but a tool works through the same discovery and call flow the Gateway already supports.

**Recommendation.** Option 3. Clients still get root-entity autocomplete and common argument validation. They get field, predicate, relation and write-body validation and autocomplete from the full schema after discovery, if their host uses it. The read planner keeps its typed validation, permission proof and budgets (D0064–D0066). Read `invalid_arguments` names the entity and argument path and gives a correction. Invalid write inputs identify the tool and direct the caller to its full schema. Write validation, stable keys and tool annotations still apply. Derive both forms from the model and the write catalog so that new entries appear automatically.

**Answer (coordinator).** Option 3. Keep the full-grant list under 50 KB. Describe one granted entity or mutation at a time. Use the same response for unknown and ungranted names. Preserve server validation and write annotations.

### P0114-1: Answer list-only reads and refresh the list during the first detail load

- Date: 2026-11-30
- Issue: 0114
- Author: agent-2
- Status: accepted as D0078 (coordinator)

**Context.** Pilot 2026-11-30 06:40Z, after the 0100 deploy: `invoices`, `service_orders` and `cash_entries` have `initial_load_done = false`. The invoices list last completed 2026-11-29 23:02Z; 1096 of 1390 invoices are `detail_pending`. An MCP list-only read (`{"entity":"invoices","fields":["id"],"limit":3}`) answers `data_not_ready`. D0072 and D0074 decide the field rule (a fresh complete list answers list-only reads; detail-only fields of pending rows wait), and the new test `TestFirstLoadListOnlyReadAnswers` pins it. They do not decide two points. First, the last complete list ages past the 15-minute interval while the first detail load runs for many hours, so even list-only reads wait. Second, one job per resource runs list, detail and finish in sequence (`internal/sync/cycle.go`), and the next list start is set only in `finish` (`internal/sync/schedule.go:8` `nextListStart`); a `Demand` (`internal/sync/demand.go` `RequestList` via `internal/jobs/queue.go:329` `RequestRun`) cannot start a new list while the job cycles in its detail stage. The flag `initial_load_done` is set only in `finish` (`internal/sync/cycle.go:322`) and no read path consults it (`replica.read_coverage` returns only the list observation, `internal/storage/migrations/037_continuous_list_coverage.sql`), so splitting the flag alone changes no read outcome. Pilot numbers: invoices checkpoint `Stage=detail`, `Started=2026-11-29T23:02:09Z`, `Total=1390`, `Offset=1390`, `Attempts=683`; coverage `lag=00:12:59` (the list sweep took about 13 minutes); about 300 details in 7.7 hours (circa 39 per hour, one Olist call per job run); 1089 rows still pending. At that pace the list stays stale for about one more day.

**Options.** A: let a list-only read use the last complete list generation with a longer age bound while the first detail load runs, and keep detail-gated fields at `data_not_ready`. B: interleave a list refresh during a long detail stage without losing detail progress (the checkpoint keeps the detail cursor). Both keep the budget values unchanged. A changes the read freshness rule (coordinator design). B changes sync scheduling (coordinator design).

**Recommendation.** Ask the coordinator to choose between A and B, or a mix: A restores list-only reads at once, B bounds how stale the answer can get. Implement nothing for either part until decided.

**Answer.**

### P0121-1: Return live documents through MCP

- Date: 2026-11-30
- Issue: 0121
- Author: agent-2
- Status: accepted as D0081 (developer)

**Context.** D0068 gives MCP clients a URL for an invoice proof. The V1 brief for issue 0121 asks MCP to fetch all five live document kinds and return the proof as an embedded resource.

**Options.** Keep proof downloads on the HTTP route, or let `read_document` return a bounded embedded resource.

**Recommendation.** Apply the V1 requirement. Use one live fetch path with the same account, grant, rate and upstream response checks for HTTP and MCP. Keep the invoice URL available for files over the MCP result limit.

### P0123-1: Add business dates, window coverage and dimensions to MCP reads

- Date: 2026-11-30
- Issue: 0123
- Author: agent-2
- Status: accepted (D0083)

**Context.** The agent report asks for sales by month, due bills, sales by seller and customer, and product rankings. Both code reviews confirm the gaps. The query model enables predicates from typed, indexed columns, but few business fields have those indexes. The list proof currently uses one whole-resource observation per account. Root ordering uses `(account_id, olist_id)`, and aggregate pages fail when another group exists. See `internal/query/read_model.go:230`, `internal/replica/read_schema.go:38`, `internal/query/extent.go:18`, `internal/query/compile.go:73`, and `internal/query/execute.go:213`.

**Options.** Keep whole-resource proof for every query. This has lower implementation cost, but an agent cannot use a completed month during a long initial load. Use every Olist filter to create its own coverage. This multiplies jobs and makes absence and deletion unsafe when filters differ. Use reviewed calendar windows for a small set of list dates, and whole-resource proof for other filters. This gives one set of reusable observations with bounded work.

**Recommendation.** Adopt reviewed calendar windows. Keep one typed plan and one SQL statement for the answer. The plan supplies both result predicates and the observations required to prove them. Apply the same account, module and fixed-filter checks to fields used in selection, filters, sort, grouping, metrics and relation paths. Keep the HTTP mirror contract and the whole-list order proof for the mirror (ARCH.md, D0050, D0062, D0064 to D0067, D0072). Keep observation time and progress internal (D0074).

#### Predicates and indexes

Use the existing `where` shape. Business dates support `eq`, `in`, `gte` and `lte`. `eq`, `gte` and `lte` take one value. Date `in` takes at most the existing 25 values. Date-only fields use `YYYY-MM-DD` and inclusive bounds. Instants require RFC 3339 with an explicit offset and use inclusive bounds at stored precision. For a date range, the business calendar is `America/Sao_Paulo`. The SQL uses typed parameters and direct column comparisons. Null dates do not match a date predicate. Intersect repeated conditions and the applicable fixed filters per account. Preserve the rejection for a caller predicate on a fixed field, including when a relation path gives that field another name (`internal/query/plan.go:268`). Retain the reviewed status labels and use `eq` and `in` for statuses and text keys. Report an unmapped status through the existing label error path. See `internal/query/arguments.go:79` and `internal/query/execute.go:239`.

| Root | Add date predicates and date sort | Add `eq` and `in` predicates | Current mapping |
|---|---|---|---|
| `orders` | `created_at` as a calendar `date` | Keep `order_number` and `status` | `internal/replica/registry.go:260` |
| `receivables`, `payables` | `issue_date`, `due_date` | `status`, `document_number` | `internal/replica/registry.go:388` |
| `invoices` | `issue_date`, `expected_date` | `status`, `type` | `internal/replica/invoice_fields.go:4` |
| `cash_entries` | `date`, `accrual_date` | `type` | `internal/replica/registry_m.go:24`, `internal/replica/registry_m.go:46` |
| `bank_statements` | `date` | Existing keys | `internal/replica/registry_m.go:53` |
| `quotes` | `date`, `next_contact_at` | `status`, `quote_number` | `internal/replica/registry_k.go:42` |
| `purchase_orders` | `date`, `expected_date` | `status`, `number` | `internal/replica/registry_n.go:32` |
| `service_orders` | `date`, `expected_date`, `completed_at` | `status`, `service_order_number` | `internal/replica/registry_l.go:24` |
| `contacts` | `created_at` (instant) | `status`, `tax_id`, existing `code` | `internal/replica/registry.go:354` |
| `products` | None in this increment | `status`, `sku` | `internal/replica/registry.go:298` |
| `stock_items` | None in this increment | `sku`, `code` | `internal/replica/registry_h.go:45`, `internal/storage/migrations/042_stock.sql:7` |
| `shipments` | `date` | Existing keys | `internal/replica/registry_i.go:28` |
| `picking_orders` | `issue_date`, `order_date` | `status` | `internal/replica/registry_p.go:58` |
| `order_items` | `order.created_at` through the parent | `order.status` and the product identity through their keys | `internal/replica/registry.go:330` |
| `sellers`, `product_categories`, `revenue_expense_categories`, and other roots | Existing field set in this increment | Existing field set in this increment | `internal/query/read_model.go:74`, `internal/replica/registry.go:331`, `internal/replica/registry_b.go:27`, `internal/replica/registry_c.go:68` |

Migrate `orders.created_at` from text to PostgreSQL `date`. Use the same strict calendar parser for backfill and list and detail ingress. The detail `data` example is a date. Check the stored list `dataCriacao` forms with fixtures. If a verified format carries an instant, convert it in the business zone before taking the date. Keep raw bodies and count invalid legacy values by account and resource for operator repair. An invalid value has no typed date and cannot prove a dated window. Keep list provenance for the coverage date. If list and detail supply incompatible dates, withhold the affected coverage and recheck before the two values can drive different membership. Check the mirror date predicate and its JSON output on upgrade. Use the typed column for pending-detail priority too (`internal/storage/migrations/049_pending_detail_indexes.sql:7`). See `olist-api` `operations/get_pedidos.md:64`, `schemas/ListagemPedidoModelResponse.md:30`, `schemas/ObterPedidoModelResponse.md:113`, `internal/storage/migrations/008_orders.sql:49`, `internal/replica/registry.go:265`, and `internal/replica/typed_fields.go:140`.

Add valid unconditional account-leading btrees for the advertised predicates. Use `(account_id, date_field DESC NULLS LAST, olist_id ASC)` for root date sorts and `(account_id, key)` for status and exact lookups. Reuse equivalent indexes. Back the canonical contact document with an indexed typed column. Test that the read role can select it and that only the intended descriptor fields gain predicate or sort support. Keep detail-queue partial indexes for their purpose and verify FK indexes under D0067. Add an observation declaration with each detail-only date, status or key. See `internal/replica/read_schema.go:38`, `internal/query/read_model.go:260`, `internal/storage/migrations/039_typed_read_requirements.sql:1`, and `internal/storage/migrations/048_pending_detail_date.sql:1`.

#### Range coverage

The pinned `olist-api` contract is SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`. The following matrix separates a documented fetch parameter from a usable coverage mapping. D0063 requires a live check before a mapping can prove coverage. The coordinator records the authorized check in `docs/status.md`. Until then, use whole-list proof. The live check must verify the returned row date, boundary inclusion, pagination and ordering on tied dates, empty windows and required status partitions. A window request may fetch a verified wider interval if each returned row has a reliable date for local assignment. `orderBy=desc` gives a direction where supported. The sort key and stable ordering on ties are unconfirmed in the pinned operations below. The scheduler supplies newest-first order by picking windows, and traverses every page of each window.

| Root or dependency | Documented Olist list dates and sort | Coverage proposal |
|---|---|---|
| `orders` | Creation `dataInicial` and `dataFinal`, update `dataAtualizacao`, `orderBy`. `operations/get_pedidos.md:64` | First mapping for `created_at`. Update overlap is a positive refresh only. |
| `receivables`, `payables` | Issue `dataInicialEmissao` and `dataFinalEmissao`, due `dataInicialVencimento` and `dataFinalVencimento`, `orderBy`. Receivables also have `dataAtualizacao`. `operations/get_contas-receber.md:71`, `operations/get_contas-pagar.md:71` | Independent issue and due windows after verification. Start with issue dates. Treat due dates as movable. |
| `cash_entries`, `bank_statements` | `dataInicial` and `dataFinal`, `orderBy`. Cash uses entry issue date. Statements use statement date. `operations/get_caixa.md:44`, `operations/get_extratos-bancarios.md:43` | Candidate for each root's `date`. Cash `accrual_date` uses whole-list proof. |
| `invoices` | `dataInicial` and `dataFinal` describe creation date, `orderBy`. The response has `dataEmissao`. `operations/get_notas.md:61`, `schemas/BaseNotaFiscalModel.md:69` | Use whole-list proof for `issue_date` and `expected_date`. Enable issue windows only if Olist confirms the filter includes every invoice with the requested issue date and the live fixtures verify the mapping. |
| `quotes` | `dataInicio` and `dataFim`, no `orderBy`. `operations/get_orcamentos.md:53` | Candidate for quote `date`. `next_contact_at` uses whole-list proof. |
| `purchase_orders` | Creation `dataInicial` and `dataFinal`, `orderBy`. `operations/get_ordem-compra.md:34` | Candidate for `date` after proving that the returned `data` is that creation date. `expected_date` uses whole-list proof. |
| `service_orders` | Issue `dataInicialEmissao` and `dataFinalEmissao`, `orderBy`. `operations/get_ordem-servico.md:63` | Candidate for `date`. Sweep all registry status partitions before publication (`internal/replica/registry_l.go:54`). Other dates use whole-list proof. |
| `shipments`, `picking_orders` | `dataInicial` and `dataFinal`, `orderBy`. Shipments filter grouping dates. Picking filters order dates. `operations/get_expedicao.md:43`, `operations/get_separacao.md:45` | Check shipment `date` and picking `order_date` before enabling windows. Picking `issue_date` uses whole-list proof. Include all supported picking origins in the check. |
| `crm_subjects` and CRM children | Subjects have `dataInicial` and `dataFinal` with `filtrarPor`. Action and annotation lists require a subject ID and have date bounds. `operations/get_crm-assuntos.md:1`, `operations/get_crm-assuntos-idAssunto-acoes.md:1`, `operations/get_crm-assuntos-idAssunto-anotacoes.md:1` | Keep current proof. A later registry entry needs one verified field per criterion, plus the parent observation for child routes (`internal/replica/registry_c.go:62`, `internal/replica/registry_o.go:53`). |
| `contacts`, `products`, `stock_items` | Contacts have single `dataCriacao` and `dataAtualizacao` parameters plus `orderBy`. Products have single `dataCriacao` and `dataAlteracao` parameters and no `orderBy`. Stock has single `dataAlteracao`. `operations/get_contatos.md:105`, `operations/get_produtos.md:69`, `operations/get_estoque.md:1` | Whole-list proof. An update filter alone cannot prove membership or deletion for a business date. |
| `sellers`, `product_categories`, `revenue_expense_categories`, `financial_accounts`, `bank_accounts`, `services` | No list date parameter. Financial accounts, bank accounts, services and revenue/expense categories have `orderBy`. `operations/get_vendedores.md:1`, `operations/get_categorias-todas.md:1`, `operations/get_categorias-receita-despesa.md:1`, `operations/get_contas-financeiras.md:1`, `operations/get_contas-bancarias.md:1`, `operations/get_servicos.md:1` | Whole-list proof. Other roots have no window mapping in this proposal. |
| Other account-level reads | No list date parameter in `operations/get_contatos-tipos.md:1`, `operations/get_crm-estagios.md:1`, `operations/get_info.md:1`, `operations/get_depositos.md:1`, `operations/get_formas-envio.md:1`, `operations/get_formas-pagamento.md:1`, `operations/get_formas-recebimento.md:1`, `operations/get_grupos-tags.md:1`, `operations/get_intermediadores.md:1`, `operations/get_listas-precos.md:1`, `operations/get_marcas.md:1`, `operations/get_meios-recebimento.md:1`, `operations/get_orcamentos-modelos.md:1`, `operations/get_tags.md:1`, `operations/get_usuarios.md:1` | Whole-list proof where the descriptor has a list root. |
| `order_items` | No standalone order-item list. Order detail supplies `itens`. `operations/get_pedidos-idPedido.md:1`, `schemas/ObterPedidoModelResponse.md:1` | Inherit the order extent and require the items observation for every candidate parent. |

- Store coverage by `(account_id, resource, date_field, window_start, window_end)`. Use canonical business-calendar months `[start, end)` initially. Split a window into canonical days on repeated pagination instability or a verified provider size limit, and require proof for every day of a split month. Each proof has a completed generation, observation time and duration. Keep one active checkpoint and a set of distinct seen IDs per work unit, shared across retries and all required partitions. Use a separate position and membership record for a window. Whole-resource list order uses its existing scan and positions (`internal/replica/scan.go:25`, `internal/replica/scan.go:134`). An upgrade starts with no window proofs. A current whole-resource proof can answer a dated query immediately.
- Start with the current month and work backward. A whole-list observation can set the oldest stored month for routine backfill. An empty month alone gives no history boundary. Put earlier or future finite windows on the explicit demand path. Reuse the account budget, list lease and checkpoint rules. Keep the existing whole-resource reconciliation on its own schedule, including null dates and unbounded history. Due list work keeps priority over bounded detail batches. Within the list lane, serve explicit missing-window demands and interleave refresh and backfill so polling cannot hold a list lease or starve either kind of work. Deduplicate by the canonical work key. Bound the number of active jobs per resource and enqueue a bounded batch of missing windows per demand. Reuse the D0078 gap and lead rules with each unit's measured duration. Historical windows have the same freshness limit as the resource, and refresh on demand if the budget does not keep them current. See `internal/sync/demand.go:16`, `internal/sync/cycle.go:363`, and `internal/replica/registry.go:112` for the current demand, completion and child-window mechanisms.
- Use the normal typed ingest and revision fences. Resume from the committed checkpoint. Accept a run only after all pages finish with consistent totals and distinct IDs per partition, valid dates and no observation or write conflict that changes membership. Treat duplicate IDs within a partition, unexpected dates outside a verified fetch envelope, and partial or failed pages as failed proof. Offset pages with stable totals can still skip rows when the source changes. Record that upstream limitation in the live check. Require evidence that the eligible route yields complete sweeps under the approved pagination and reconciliation rules. Leave the route on whole-list proof if this fails. The final transaction applies membership, records any misses and publishes coverage together under account replica lock, coverage, then job lock. Keep the prior complete observation until publication or expiry. A read during the run uses the last proof and admissible newer observations, as in D0072. Use the actual seen-ID set and revision-fenced positive observations for window membership. A newer scan revision by itself supplies no membership evidence for another window or field. See `internal/replica/scan.go:45`, `internal/replica/orders.go:74`, and `internal/sync/cycle.go:369`.
- Reconcile only rows of the account with a proven list date inside the exact canonical window. Exclude a missing row from that window's new membership. Count at most one miss per completed sweep for the same membership, and clear the miss on a newer positive observation. After two complete absences, tombstone only if the route has a verified immutable membership date, or a canonical detail read confirms deletion. For movable dates, a successful detail read or newer list observation can show the row moved. Move membership, clear old absence evidence, and invalidate affected proofs if the change cannot be applied to both scopes. If the scope is unknown after a confirmed write, fence all active windows for that resource until the record is reobserved. Keep unresolved window absence local. Let the full sweep reconcile account-wide deletion for a route without a definitive detail check. Other windows, other date fields, null dates, older revisions and writes after sweep start cannot supply absence evidence. See `internal/replica/scan.go:60`, `internal/replica/orders.go:74`, and `internal/query/extent.go:206` for current fences and membership.
- The planner derives a finite union of business-calendar spans from date `eq`, `in`, or bounds that give both ends after applying fixed filters. Choose one eligible list-backed date axis per root and account. It is sufficient if that axis covers a superset of every possible match. Whole-list proof covers an unbounded query, a detail-backed date, a date with no verified mapping, or a caller with no date predicate. When the whole-list proof is stale or absent, require fresh proof for every window intersecting every requested span in every selected account. A fresh empty window is proof. Use the same account and window membership in the proof and answer SQL. A gap requests that work and returns `data_not_ready` with a delay and a hint to narrow the date range or wait. A range on one account or date field cannot prove a gap on another. Known-ID age checks use the existing path (`internal/query/extent.go:18`, `internal/query/execute.go:150`).
- Establish the list extent before using a predicate that reads a detail or a relation. Within it, narrow candidate rows only with already proved predicates. For each remaining candidate, require every used detail field or FK observation before letting it remove a row or set a sort key, group or metric. A to-one target must prove the observation that provides its key or label. A missing target observation wakes the correct target job. A known null reference may produce a null group. A pending or unresolved target cannot be counted as null. The parent detail and each owned collection retain their independent completion rules. A detail gap wakes detail work while list-only calls continue. Apply the age rule to separately fetched collections and known-ID reads (D0074, D0078, D0079). See `internal/query/extent.go:112`, `internal/query/read_model.go:181`, and `internal/sync/demand.go:23`.

#### Sort, groups and paging

- Add root `order_by: [{"field":"created_at","direction":"desc"}]`. Start with one reviewed typed date, `asc` or `desc`, `NULLS LAST`, then `(account_id ASC, olist_id ASC)`. Keep the default key order. On `order_items` use `(account_id, order.olist_id, ordinal)` after the parent date. The row compiler uses the same ordering and keyset comparison inside and outside the root-page CTE. Use explicit null rank in the cursor boundary. Mixed directions use a lexicographic disjunction with null-safe equality on the prefix. Reject sort for known-ID reads. Preserve ordinary offset requests and forbid offset with a cursor. See `internal/query/plan.go:146` and `internal/query/compile.go:73`.
- Preserve `group_by: ["status"]`. Also accept objects, for example `group_by: [{"field":"created_at","period":"month"}, "status"]`. Use `day`, `week` or `month`. Convert instants to `America/Sao_Paulo` before truncation. Pass SQL dates through as local dates. Emit the bucket start as `YYYY-MM-DD` under the field name. ISO weeks start Monday. Allow one grouping expression per output field. Count and sum keep their existing meaning. A calendar bucket uses the date selected by the caller. This supports queries by due date and month. An aging rule or a cash balance calculation needs its own business definition.
- For aggregates, default to the current per-account grouping. Allow explicit `group_scope: "combined"` for supported dimensions across the granted account set. Sum matching rows across accounts without deduplicating records or inferring purchase, billing or commission rules. Reject `combined` stock totals until the stock scope in PLAN.md is decided. Order groups by their full typed tuple with explicit null ordering. To support product ranking, allow one selected numeric metric as the leading sort key, for example `order_by: [{"metric":"sum","field":"quantity","direction":"desc"}]`. Append the full group key for ties. Use the unformatted database value in comparison and serialization. Apply cursor, lookahead and limit after grouping in the same statement. Set the group page default to 10 and maximum to 75, with lookahead charged to the 100-row budget. Keep the 25-row selector cap for ordinary rows and includes. Charge group dimensions and metrics to the node budget and retain time and byte limits (D0066, `internal/query/execute.go:22`).
- Version the encrypted opaque cursor. Store the typed boundary and null rank plus immutable tie key for rows, or the group tuple and optional metric for groups. Bind it to the normalized query, account selection, version, order and grant. Store a fixed-size digest of the ordered coverage generation set for the selected proof, plus the dependencies of filters, dimensions, sort and metrics. Do not serialize an unbounded window list. Keep the current 2048-character limit. For variable-length group keys use a bounded encrypted locator that can recover the last key in the proved snapshot, or reject a grouping field whose encoded key cannot fit before issuing pages. The implementation must show that all advertised dimension keys can page. Invalidate a cursor on a changed proof or an accepted content change that can change membership or ordering between pages. Use transactional change counters for the relevant root, parent collections and dimensions, with a conservative per-account/resource counter first. Advance counters on changes to values, not on a repeated observation with the same values. This also fences item ordinal reuse after replacement and metric ranks after detail changes. Read proofs, counters and results in the same snapshot. When a version, proof or cursor is invalid, return the cursor error with a restart hint. See `internal/query/cursor.go:10`, `internal/query/typed_request.go:115`, `internal/query/execute.go:177`, and `internal/query/compile.go:114`.

#### Dimensions and multiempresa

- Extend the typed field reference to accept a reviewed, dot-separated to-one path in `where` and `group_by`, for example `seller.id`, `customer.tax_id`, `category.id`, `product.sku` and `order.created_at`. The descriptor lists the actual path for each entity. Use `group_by` independently of projection `include`. Bind each path segment as a declared relation with its FK, same-account trigger, index, target grant, fixed filters and observation. Use the FK for the join and the indexed target field for key lookup. One target row per FK prevents fan-out. An absent optional reference leaves the fact in a null dimension group. A reference excluded by a target fixed filter contributes no target value or identity, and a predicate on that reference does not match. Fail closed if any hop or fixed filter cannot be proved. See `internal/query/read_model.go:150`, `internal/query/extent.go:172`, `internal/replica/registry.go:272`, and `internal/replica/registry_b.go:27`.
- Product and contact records stay account-local. A multi-account filter finds visible `sku` or `tax_id` values in each authorized account and follows the joined IDs in that account. It never looks up one account's Olist ID in another account. For grouping, use the canonical business key of the actual joined row. Preserve `sku` case and leading zeroes. Treat an empty or all-whitespace SKU as missing. Normalize CPF/CNPJ by stripping documented formatting characters and storing the digits as text. Accept only the CPF/CNPJ lengths and a valid check digit for a cross-account identity. Keep existing contact display data, and treat invalid or missing keys as unassigned. Retain every matching fact if more than one visible record has the same valid key in an account. Each fact joins by its own FK once. Do not resolve a key to an arbitrary account-local ID. Group missing keys under a null bucket that means unassigned, with no person or product identity implied. Use the same identities on the `contacts` and `products` roots and on authorized relations to them. On `stock_items`, permit only `sku` as a product identity across accounts. Restrict `code` to one account. The developer's multiempresa identity rule is D0082 item 6. The contract fields are in `olist-api` `schemas/BaseContatoModel.md:1` and `schemas/ListagemProdutosResponseModel.md:1`.
- A single-account read may use `seller.id` or `category.id`. The group result for those paths carries `id` and `label`. Use the seller name or category path as the label and keep it out of the identity tuple. For example, a group can contain `"seller.id":{"id":17,"label":"North"}`. Product SKU groups return the SKU. Customer groups return the protected identifier below. Sellers have an ID and a name in the embedded seller model. The standalone seller list embeds a contact summary and status. Its filters do not establish a portable seller key. Category labels and paths need a separate identity rule before use as cross-account keys. Require a single account for seller and category identity filters and groups, and reject caller Olist-ID filter and group keys with several accounts. Account-local IDs may still appear in projections with the account as context. Mandatory credential predicates still apply in their declared account. See `olist-api` `schemas/VendedorResponseModel.md:1`, `schemas/ListagemVendedoresModelResponse.md:1`, `operations/get_vendedores.md:1`, `schemas/ListarArvoreCategoriasModelResponse.md:1`, and `schemas/CategoriaReceitaDespesaResponseModel.md:1`.
- Treat `tax_id` as personal data even when used only as a predicate or grouping key. Use the Contacts module and the account's fixed filters (D0065). Return the clear value only on explicit authorized contact-field projection. In aggregate groups, emit an opaque credential-scoped identifier for a non-null tax group. Use a keyed digest with distinct purposes for contact group labels and cursors. A missing key returns null. Use the clear canonical value only inside SQL and encrypted cursor state where needed. Redact it in applied-filter echoes, access logs, errors, hints and telemetry. A schema example uses only types or fictional data. Separate the public selector from its internal value and test denied Contacts grants and fixed filters on each account.
- `order_items` is a list-only MCP root. Authorize it through the parent Orders list capability and its fixed filters. The row plan starts from candidate authorized orders, checks `items` completion on all of them, and joins their item rows. An explicit `[]` proves zero items. An absent or null array gives no proof. If the observation marker is missing for existing orders, backfill from a stored array only and queue the remaining orders for detail work. Set the marker with item replacement in the same transaction and make a changed or tombstoned parent invalidate it. Expose parent date, status and other reviewed dimensions through their paths. No standalone Olist item operation is needed. Use typed `quantity`, `unit_price` and a shared `numeric` expression or generated column for `line_total = quantity * unit_price` in BRL. A missing operand yields null. No early rounding. The line value is gross, because the detail schema supplies quantity and unit price and lists discount at the order level. See `olist-api` `schemas/ItemPedidoResponseModel.md:18` and `schemas/ObterPedidoModelResponse.md:1`, plus `internal/replica/orders.go:206`, `internal/storage/migrations/008_orders.sql:90`, and `internal/query/read_model.go:74`.

For a top-five product report across selected accounts, the tool can run this read after the item and product observations are complete.

```json
{
  "entity": "order_items",
  "accounts": ["empresa_01", "empresa_02"],
  "where": [
    {"field": "order.created_at", "operator": "gte", "values": ["2026-10-01"]},
    {"field": "order.created_at", "operator": "lte", "values": ["2026-10-31"]}
  ],
  "group_by": ["product.sku"],
  "group_scope": "combined",
  "sum": ["quantity", "line_total"],
  "order_by": [{"metric": "sum", "field": "quantity", "direction": "desc"}],
  "limit": 5
}
```

#### Optional total and discovery

Use `total: true` on a list or grouped read to request a top-level integer `total` before cursor, offset and limit. Count visible matching facts for a row list and result groups for an aggregate. Keep `count: true` as the per-group count metric. Use the proved and filtered SQL input for the requested count in the same snapshot and statement. Return the count independently of page rows so an offset past the last page still reports the total. Return `total: 0` for an empty row list and preserve the existing empty ungrouped aggregate row semantics. Omit `total` and its count work by default. Every page returns `rows` and `has_more`. Include `cursor` when there is another page. A grouped rank request uses the same page shape and budgets. See `internal/query/read_schema.go:85`, `internal/query/compile.go:114`, and `internal/query/execute.go:213`.

`describe {"entity":"orders"}` returns `input_schema` for the root arguments and `relations`, a flat direct map keyed by relation name. Each map value has `target`, `cardinality` (`one` or `many`) and `default_limit`. Use 1 for to-one. Set a default of 10 for to-many when the caller omits `limit`, and charge it to the existing row budget before execution. The current planner requires an explicit to-many limit (`internal/query/plan.go:214`). Mark fields with `detail_only` metadata and state date type, time zone, supported filter and sort operators, group periods and page caps. The root schema shows a compact include shape. `describe {"entity":"orders","relation":["items","product"]}` returns the full typed selector for that path and the flat map for its direct edges. Validate the complete path under the common-account module grants and the depth limit. Unknown and ungranted paths share the structured unavailable error. Keep `describe {"tool":"…"}` for tool schemas. Generate each view from the runtime descriptor and coordinate the response wrapper with 0122. See `internal/mcp/describe.go:19` and `internal/query/read_schema.go:16`.

#### Implementation issues

Labels below are dependencies for scheduling. The coordinator assigns issue IDs after accepting the proposal. Each issue includes focused fake-Olist or PostgreSQL tests for the behavior it adds.

| Work | Depends on | `touches:` | Size and acceptance |
|---|---|---|---|
| A. Type and index the first business fields | 0122 | `internal/storage/migrations`, typed maps in `internal/replica`, replica and mirror tests | M. Verify old rows, the typed orders date, date bounds and enum cases. Verify the mirror result for stored and new rows. Add the canonical `tax_id` index and keep raw field projection. |
| B. Window proof and sync | A for orders; start protocol and fixture work after approval | `internal/sync`, `internal/replica` scan and coverage files, `internal/jobs` if needed, migrations and sync tests | L. Split into proof storage and reconciliation, then job wiring. Enable orders only after D0063 verification. Test retries, restarts, tied dates, empty windows, partition or page failure, date moves, write races and two successful absences. |
| C. Typed sort, period groups, paging and totals | 0122; merge A before enabling the new fields | `internal/query` planner, compiler, cursor, schema and execution files, query and MCP tests | L. Split row sorts and cursor encoding from period groups and totals. Verify tied and null dates, offset and cursor, 26 or more groups, changed ranks, empty totals, and omitted count work. Start against existing typed fixtures while A or B runs. |
| D. Range-aware MCP admission and demand | B and C | `internal/query` extent, demand and execution files, MCP read wiring and integration tests | M. Answer a covered date range before whole-resource load. Reject missing coverage in any selected account. Wake the right job for a detail gap. Keep whole proof for unsupported ranges. |
| E. To-one dimensions and multiempresa keys | A and C | `internal/query` field references, plan, compile and proof, discovery and tests | L. Split typed relation paths from multiempresa modes. Test same Olist IDs in different accounts, same business keys with different IDs, duplicate and missing keys, label grouping, fixed filters, redaction and denied modules. Schedule query-file edits after D or use disjoint files agreed by the coordinator. |
| F. Order-item collection and root | A for typed order date; E and D for the root | `internal/replica/orders.go`, order-item registry and observation migration, then `internal/query` and MCP root tests | L. Start the collection marker and gross line value after A, in parallel with query work. Wire the root after D and E. Test empty and missing arrays, out-of-range parents, fixed filters, replacements and ranks across accounts. |
| G. Compact discovery | 0122; finish field and path metadata after C and E | `internal/mcp/describe.go`, query discovery files and tool tests | M. Prove bounded direct maps, depth and module filtering, and full on-demand selector validation. Start the response contract and path tests while B or F runs. |
| H. Verify and enable further windows | D plus live verification per mapping | Registry window declarations, sync fixtures, `docs/status.md` and targeted integration tests | M per resource family. Land independently after each mapping passes the boundary and pagination checks. |

Run A, B's protocol work and C in parallel where their `touches:` stay disjoint. Then run D beside F's storage work and G's MCP response work. Assign migration sequence numbers before parallel migration edits. Merge compiler and discovery edits in dependency order. Record the approved bounds, cursor contract, and coverage model in ARCH.md and the decision log when the coordinator accepts them.

**Answer (coordinator, 2026-11-30).** Accepted as D0083 with the developer's changes: no `tax_id` redaction or opaque group identifier (an outside proxy masks personal data); seller identity across accounts is the seller's CPF; no `group_scope: "combined"`, groups stay per account; live window checks authorized with the read-only pilot credential; invoice windows follow the date the list filter really uses.

### P0138-1: Fit typed write schemas within the tool listing limit

- Date: 2026-11-30
- Issue: 0138
- Author: agent-2
- Status: accepted (coordinator)

**Context.** The full-grant listing uses 55,064 bytes with type-only write properties and no write `$defs`. The existing test requires fewer than 50,000 bytes. D0077 keeps descriptions, annotations, and required argument names in the listing. The write body types come from the pinned catalog. There are 77 object bodies and 26 array bodies.

**Options.** Keep all property types and change the byte limit, which the issue currently forbids. Keep the limit and allow `{}` for selected common arguments, which requires an exception to the type rule. Move discovery details out of the listing, which needs a change to D0077 and could affect clients that use those details.

**Recommendation.** Keep the limit and permit `{}` for enough common write arguments to fit. Keep the body type, required names, annotations, and descriptions. The full schema and call validation retain all types.

**Answer (coordinator, 2026-11-30).** Keep the 50,000-byte bound (do not raise it). In the compact write listing, emit the JSON object `{}` (never the boolean `true`) for the common arguments `account`, `idempotency_key` and path IDs as needed to fit; keep the real top-level `type` of `body`, and of `query` if it fits. Keep the wire regression test (no boolean schema anywhere in `tools/list`) and assert that `{}` stays an object after marshal. Full types stay in `describe`.


### P0151-1: Permit budget schedule objects in PostgreSQL

- Date: 2026-12-04
- Issue: 0151
- Author: agent-1
- Status: accepted (D0089)

**Context.** D0089 specifies a JSON object with `base_share` and `ranges`, legacy array reads, and zero SQL migrations. Migration 059 limits `accounts.budget_schedule` to nonempty JSON arrays or SQL NULL. A throwaway PostgreSQL container rejected the object insert with SQLSTATE `23514` after applying migration 059. The migration populated the legacy array and preserved the NULL default.

**Options.** Add a schema migration that accepts both JSON formats. Keeping zero SQL migrations requires defining an array encoding that can retain the base share and identify exception windows separately. A legacy full-week array alone cannot retain this distinction in all cases.

**Recommendation.** Approve one schema migration that replaces the check constraint. Keep both shapes readable, write the canonical object, and keep SQL NULL for the environment default. Apply the migration without converting existing rows. Test legacy reads, object writes and reads, and a reset against PostgreSQL.

**Answer (coordinator, 2026-12-04).** Add schema migration 061. PostgreSQL accepts both JSON formats and SQL NULL. Keep existing rows as they are and store new saves as objects.
