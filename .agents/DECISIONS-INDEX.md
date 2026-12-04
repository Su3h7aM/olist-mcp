# Decisions index

Read this file first. It lists every decision in `.agents/DECISIONS.md` by category, one line each, so you can find what you need without reading the whole log. Open `DECISIONS.md` only for the entries that touch your work.

Rules:

- Only the coordinator edits this file and `DECISIONS.md`.
- Every new decision gets an entry here in the same commit that adds it to `DECISIONS.md`.
- Put the entry under its category. Reuse an existing category when one fits; add a new `##` heading only when none does. Keep categories in alphabetical order.
- One line per decision: `- [D0001](DECISIONS.md#d0001-short-title) Short title. Status.` The link is the anchor of the entry's heading in `DECISIONS.md`.
- When a decision is superseded, keep its line, mark it `superseded by D0003` and add the new decision to the same category.
- The index only grows by lines. Do not rewrite or reorder entries, except to mark a status.

## Architecture

- [D0069](DECISIONS.md#d0069-replica-parity-is-parity-of-the-data-built-by-tier-on-one-sync-registry) Replica parity is parity of the data, built by tier on one sync registry (answers P0070-1). accepted.
- [D0051](DECISIONS.md#d0051-api-mirror-agent-mcp-read-through-replica-policy-layer-and-durable-writes) API mirror of Olist with `contas`, agent MCP, read-through replica, one policy layer, durable writes, RLS and surrogate keys. accepted. (partly superseded by D0062)
- [D0058](DECISIONS.md#d0058-every-api-and-mcp-read-answers-clients-never-see-the-replica-or-the-gateway-internals) Every API and MCP read answers; clients never see the replica or the Gateway internals. accepted. (partly superseded by D0064)
- [D0050](DECISIONS.md#d0050-the-gateway-is-the-core-replica-own-api-and-mcp) The Gateway is the core: replica in PostgreSQL, own API and MCP with own SQL, one copy per account (no multiempresa merge). accepted.
- [D0062](DECISIONS.md#d0062-our-api-has-the-capabilities-of-the-olist-api-under-our-own-names) Our API has the capabilities of the Olist API, under our own names. accepted.
- [D0063](DECISIONS.md#d0063-identifiers-are-english-in-snake_case-account-values-stay-as-they-are) Identifiers are English in `snake_case`; account values stay as they are. accepted.
- [D0064](DECISIONS.md#d0064-mcp-reads-are-typed-queries-over-the-replica-the-olist-api-only-loads-data) MCP reads are typed queries over the replica; the Olist API only loads data. accepted.
- [D0082](DECISIONS.md#d0082-mcp-read-surface-after-the-agent-usage-report) MCP read surface after the agent usage report; multiempresa identity by SKU, CPF/CNPJ and seller CPF. accepted.
- [D0083](DECISIONS.md#d0083-business-dates-window-coverage-and-dimensions-in-mcp-reads) Business dates, window coverage and dimensions in MCP reads (answers P0123-1). accepted.
- [D0085](DECISIONS.md#d0085-the-replica-models-every-reference-as-a-declared-relation) The replica models every reference as a declared relation; no copied columns, except legal document snapshots. accepted.
- [D0086](DECISIONS.md#d0086-mcp-tools-and-hierarchical-grants-grouped-by-olist-module-and-capability) MCP tools and hierarchical grants grouped by Olist module and capability (56 tools, `<relation>_id`, compact discovery, `describe` paging). accepted.
- [D0072](DECISIONS.md#d0072-a-list-read-stays-answerable-while-its-resource-syncs) A list read stays answerable while its resource syncs. accepted.
- [D0067](DECISIONS.md#d0067-a-relation-exists-only-when-the-database-can-prove-it-and-the-compiler-uses-it) A relation exists only when the database can prove it, and the compiler uses it. accepted.
- [D0073](DECISIONS.md#d0073-only-the-parent-column-owns-a-child-collection) Only the parent column owns a child collection. accepted.
- [D0074](DECISIONS.md#d0074-a-list-read-proves-each-observation-by-completion-a-known-id-read-by-age) A list read proves each observation by completion; a known-ID read by age (answers P0100-1). accepted.
- [D0075](DECISIONS.md#d0075-the-sandbox-fake-serves-fictional-documents) The sandbox fake serves fictional documents (answers P0101-1). accepted.
- [D0076](DECISIONS.md#d0076-the-gate-runs-every-contract-test-against-the-pinned-contract) The gate runs every contract test against the pinned contract. accepted.
- [D0077](DECISIONS.md#d0077-mcp-tools-list-compact-schemas-describe-returns-the-full-schema-on-demand) MCP tools list compact schemas; `describe` returns the full schema on demand (answers P0115-1). accepted.
- [D0078](DECISIONS.md#d0078-the-list-refresh-never-waits-for-detail-work) The list refresh never waits for detail work (answers P0114-1). accepted.
- [D0079](DECISIONS.md#d0079-each-owned-collection-carries-its-own-observation) Each owned collection carries its own observation. accepted.
- [D0066](DECISIONS.md#d0066-every-read-has-a-hard-budget-depth-nodes-rows-and-time) Every read has a hard budget: depth, nodes, rows and time. accepted.

## Build and tooling

- [D0056](DECISIONS.md#d0056-gitleaks-scans-the-change-for-secrets-in-the-gate) Gitleaks scans the change for secrets in the gate, offline, with exact reviewed exceptions. accepted.
- [D0065](DECISIONS.md#d0065-permissions-mirror-the-olist-module-scopes-and-the-compiled-plan-proves-the-slice) Permissions mirror the Olist module scopes, and the compiled plan proves the slice. accepted.
- [D0071](DECISIONS.md#d0071-module-capability-sets-come-from-the-olist-application-screen-tag-to-module-assignments-by-logic) Module capability sets come from the Olist application screen; tag-to-module assignments by logic. accepted.
- [D0053](DECISIONS.md#d0053-the-mcp-server-uses-the-official-go-mcp-sdk) The MCP server uses the official Go MCP SDK (`v1.8.0`), only in `internal/mcp`. accepted.
- [D0048](DECISIONS.md#d0048-always-use-the-latest-stable-release-of-every-dependency) Always use the latest stable release of Go, modules, tools and references. accepted.
- [D0001](DECISIONS.md#d0001-go-toolchain-module-and-checks) Go 1.27.4 pinned, module path, gofmt and go vet as checks. accepted.
- [D0043](DECISIONS.md#d0043-configuration-only-from-environment-variables) Configuration only from environment variables. accepted.
- [D0045](DECISIONS.md#d0045-dashboard-stack-and-management-through-the-dashboard) Dashboard stack (Datastar, templ, DatastarUI, Tailwind) and management through the dashboard. accepted.
- [D0035](DECISIONS.md#d0035-gateway-dependencies-for-storage-oauth-and-budget) Gateway dependencies: pgx v5, x/oauth2, x/time/rate; own embedded SQL migrations. accepted.
- [D0052](DECISIONS.md#d0052-xerj-is-the-local-knowledge-tool-for-agents) XERJ is the local knowledge tool for agents: node, prefixes, corpora, MCP for every agent. accepted.
- [D0059](DECISIONS.md#d0059-the-dashboard-behaves-as-one-application-in-place-navigation-and-stacked-dialogs) The dashboard behaves as one application: in-place navigation and stacked dialogs. accepted.
- [D0060](DECISIONS.md#d0060-datastar-is-the-only-javascript-in-the-dashboard) Datastar is the only JavaScript in the dashboard; state-changing actions never retry. accepted.
- [D0061](DECISIONS.md#d0061-the-dashboard-uses-the-solar-icon-set-vendored-as-inline-svg) The dashboard uses the Solar icon set, vendored as inline SVG (CC BY 4.0). accepted.

## Olist API

- [D0068](DECISIONS.md#d0068-documents-are-fetched-from-olist-on-each-request-with-no-cache) Documents are fetched from Olist on each request, with no cache (answers P0064-1). accepted.
- [D0031](DECISIONS.md#d0031-olist-oauth-flow-as-documented-with-a-daily-refresh-deadline) Olist OAuth flow as documented, with a daily refresh deadline. accepted.
- [D0087](DECISIONS.md#d0087-oauth-callback-authenticates-only-no-info-check-logs-every-failure-and-never-returns-502-to-the-browser) OAuth callback authenticates only (no `/info` check), logs every failure, and never returns 502 to the browser. accepted.
- [D0032](DECISIONS.md#d0032-gateway-budget-follows-the-olist-rate-limit-headers) Gateway budget follows the Olist rate-limit headers. accepted.
- [D0039](DECISIONS.md#d0039-refresh-retry-policy-after-an-uncertain-result) Refresh retry policy after an uncertain result (answers P0007-1). accepted.
- [D0057](DECISIONS.md#d0057-the-gateway-share-of-the-olist-limit-is-set-per-account-sync-uses-what-clients-leave) The Gateway share of the Olist limit is set per account; sync uses what clients leave. accepted.
- [D0084](DECISIONS.md#d0084-one-budget-share-per-account-with-weekly-time-ranges) One budget share per account, with weekly time ranges (refines D0080). accepted.
- [D0088](DECISIONS.md#d0088-budget-schedule-ranges-apply-within-each-selected-weekday-with-a-project-styled-24-hour-time-picker) Budget schedule ranges apply within each selected weekday, with a project-styled 24-hour time picker (refines D0084). accepted.
- [D0089](DECISIONS.md#d0089-budget-schedules-use-a-base-share-plus-exception-windows-with-a-read-only-weekly-preview) Budget schedules use a base share plus exception windows (no gap errors) with a read-only 7-day visual preview (refines D0084, D0088). accepted.
- [D0080](DECISIONS.md#d0080-one-budget-setting-per-account-its-share-with-an-environment-default) One budget setting per account: its share, with an environment default. accepted.
- [D0081](DECISIONS.md#d0081-live-documents-are-available-through-the-http-api-and-mcp) Live documents are available through the HTTP API and MCP (answers P0121-1). accepted.
- [D0040](DECISIONS.md#d0040-the-budget-adapts-only-to-the-per-minute-limit) The budget adapts only to the per-minute limit (short limit found live). accepted.
- [D0044](DECISIONS.md#d0044-operation-catalog-generated-from-the-openapi-document) Operation catalog generated from the OpenAPI document. accepted.

## Operations

- [D0054](DECISIONS.md#d0054-backups-with-pgbackrest-90-day-pitr-rpo-15-minutes-rto-4-hours) Backups with pgBackRest, 90-day PITR, RPO 15 minutes, RTO 4 hours, separate keyring recovery. accepted.

## Process

- [D0003](DECISIONS.md#d0003-decisions-and-status-live-in-agents-and-docsstatusmd) Decisions and status live in `.agents/` and `docs/status.md`, not `docs/adr/`. accepted.
- [D0004](DECISIONS.md#d0004-prototype-branch-is-not-reused) The `prototype` branch is not reused without a new decision. accepted.
- [D0034](DECISIONS.md#d0034-only-the-coordinator-decides-and-edits-the-governing-files) Only the coordinator decides and edits the governing files. accepted.
- [D0037](DECISIONS.md#d0037-the-proxy-depends-on-a-token-interface-the-serve-command-is-wired-in-0009) The proxy depends on a token interface; the serve command is wired in 0009. accepted.

## Security

- [D0055](DECISIONS.md#d0055-mirror-writes-require-an-idempotency-key-header) Writes require a client key (`Idempotency-Key` header in the mirror, `idempotency_key` argument in MCP tools); replay, `409` on conflict or uncertain result. accepted.
- [D0047](DECISIONS.md#d0047-the-mcp-covers-the-whole-olist-api-access-is-limited-by-configuration) The MCP covers the whole Olist API (reads, writes, deletes); access is limited by configuration. accepted. (partly superseded by D0062 and D0064)
- [D0011](DECISIONS.md#d0011-the-gateway-performs-and-owns-the-olist-oauth-flow) The Gateway performs and owns the Olist OAuth flow. accepted.
- [D0036](DECISIONS.md#d0036-gateway-schema-and-key-file-of-v01) Gateway schema and key file of v0.1. accepted; key file superseded by D0043.
- [D0038](DECISIONS.md#d0038-gateway-listeners-service-authentication-and-metrics) Gateway listeners, service authentication and metrics. superseded by D0041, D0042 (metrics part stays).
- [D0041](DECISIONS.md#d0041-the-gateway-is-a-hub-for-several-clients-with-permissions-per-credential) The Gateway is a hub for several clients, with permissions per credential. accepted.
- [D0042](DECISIONS.md#d0042-tls-ends-at-cloudflare-the-gateway-runs-behind-cloudflare-tunnel) TLS ends at Cloudflare; the Gateway runs behind Cloudflare Tunnel. accepted.
- [D0046](DECISIONS.md#d0046-persistent-access-log-per-credential-with-a-dashboard-page) Persistent access log per credential, with a dashboard page. accepted.

## Dashboard

- [D0070](DECISIONS.md#d0070-timestamps-are-stored-in-utc-and-shown-in-the-viewers-time-zone-24-hour-clock) Timestamps are stored in UTC and shown in the viewer's time zone, 24-hour clock. accepted.
