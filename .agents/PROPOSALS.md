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
