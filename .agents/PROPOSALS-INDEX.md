# Proposals index

Read this file first. It lists every proposal in `PROPOSALS.md`, one line each, grouped by status, so you can see what is open or decided without reading the whole file.

Rules:

- A sub-agent adds one line under `## Open` in the same commit that adds its proposal to `PROPOSALS.md`.
- Only the coordinator moves a line to another section and edits its status.
- One line per proposal: `- [P0005-1](PROPOSALS.md#p0005-1-short-title) Short title. Issue 0005. Status.` For an accepted proposal, name the decision: `accepted (D0040)`.
- Lines are never deleted.

## Open
- [P0100-1](PROPOSALS.md#p0100-1-use-completed-detail-observations-on-list-reads) Use completed detail observations on list reads. Issue 0100. open.
- [P0102-1](PROPOSALS.md#p0102-1-the-read-tool-schema-grows-with-the-replica-registry) The read tool schema grows with the replica registry. Issue 0102. open.
- [P0083-1](PROPOSALS.md#p0083-1-name-the-link-table-for-the-contact-types-of-a-contact) Name the link table for the contact types of a contact. Issue 0083. open.



## Accepted
- [P0151-1](PROPOSALS.md#p0151-1-permit-budget-schedule-objects-in-postgresql) Permit budget schedule objects in PostgreSQL. Issue 0151. accepted (D0089).
- [P0138-1](PROPOSALS.md#p0138-1-fit-typed-write-schemas-within-the-tool-listing-limit) Fit typed write schemas within the tool listing limit. Issue 0138. accepted (coordinator).
- [P0123-1](PROPOSALS.md#p0123-1-add-business-dates-window-coverage-and-dimensions-to-mcp-reads) Add business dates, window coverage and dimensions to MCP reads. Issue 0123. accepted (D0083).
- [P0121-1](PROPOSALS.md#p0121-1-return-live-documents-through-mcp) Return live documents through MCP. Issue 0121. accepted as D0081.
- [P0114-1](PROPOSALS.md#p0114-1-answer-list-only-reads-and-refresh-the-list-during-the-first-detail-load) Answer list-only reads and refresh the list during the first detail load. Issue 0114. accepted as D0078.
- [P0115-1](PROPOSALS.md#p0115-1-discover-mcp-argument-schemas-on-demand) Discover MCP argument schemas on demand. Issue 0115. accepted (D0077).
- [P0101-1](PROPOSALS.md#p0101-1-fake-responses-for-documents-absent-from-the-replica) Fake responses for documents absent from the replica. Issue 0101. accepted (coordinator answer).
- [P0087-1](PROPOSALS.md#p0087-1-one-relation-to-the-parent-when-a-child-names-the-parent-twice) One relation to the parent when a child names the parent twice. Issue 0087. accepted (D0073).
- [P0085-1](PROPOSALS.md#p0085-1-keep-the-complete-list-available-during-a-full-sweep) Keep the complete list available during a full sweep. Issue 0085. decided by coordinator.
- [P0073-1](PROPOSALS.md#p0073-1-confirm-the-module-for-contract-tags-without-a-matching-permission-name) Confirm the module for contract tags without a matching permission name. Issue 0073. accepted (changed: tag groups to Products; seven assignments unverified).
- [P0070-1](PROPOSALS.md#p0070-1-one-naming-pass-before-the-replica-parity-issues) One naming pass before the replica parity issues. Issue 0070. accepted (D0069, issue 0075).
- [P0060-1](PROPOSALS.md#p0060-1-verify-the-inputs-before-the-mcp-read-cutover) Verify the inputs before the MCP read cutover. Issue 0060. accepted (split: 0071, 0073, 0074).
- [P0064-1](PROPOSALS.md#p0064-1-document-storage-and-freshness) Document storage and freshness. Issue 0064. accepted (D0068, changed: no cache, developer).

- [P0054-1](PROPOSALS.md#p0054-1-replace-dashboard-scripts-with-datastar-and-native-forms) Replace dashboard scripts with Datastar and native forms. Issue 0054. accepted (coordinator answer).
- [P0049-1](PROPOSALS.md#p0049-1-show-and-grant-permissions-by-level-and-resource) Show and grant permissions by level and resource. Issue 0049. accepted (developer and coordinator).
- [P0045-1](PROPOSALS.md#p0045-1-reserve-client-capacity-when-sync-runs) Reserve client capacity when sync runs. Issue 0045. accepted (coordinator answer).
- [P0044-1](PROPOSALS.md#p0044-1-name-the-contact-resource-the-same-in-the-mcp-and-the-dashboard) Name the contact resource the same in the MCP and the dashboard. Issue 0044. accepted (coordinator answer).
- [P0042-1](PROPOSALS.md#p0042-1-use-full-scans-for-payables) Use full scans for payables. Issue 0042. accepted (coordinator answer).
- [P0041-1](PROPOSALS.md#p0041-1-use-gitleaks-to-scan-for-secrets) Use Gitleaks to scan for secrets. Issue 0041. accepted (D0056).
- [P0039-1](PROPOSALS.md#p0039-1-require-a-stable-key-for-mcp-writes) Require a stable key for MCP writes. Issue 0039. accepted (D0055).
- [P0037-1](PROPOSALS.md#p0037-1-keep-overdue-receivable-filters-on-read-through) Keep overdue receivable filters on read-through. Issue 0037. accepted (coordinator answer).
- [P0029-1](PROPOSALS.md#p0029-1-require-a-client-key-for-mirror-writes) Require a client key for mirror writes. Issue 0029. accepted (D0055).
- [P0030-1](PROPOSALS.md#p0030-1-use-pgbackrest-for-postgresql-recovery) Use pgBackRest for PostgreSQL recovery. Issue 0030. accepted (D0054).
- [P0034-1](PROPOSALS.md#p0034-1-use-the-official-go-sdk-for-mcp) Use the official Go SDK for MCP. Issue 0034. accepted (D0053).
- [P0026-2](PROPOSALS.md#p0026-2-define-coverage-for-embedded-order-references) Define coverage for embedded order references. Issue 0026. accepted (coordinator answer).
- [P0026-1](PROPOSALS.md#p0026-1-verify-order-list-predicates-that-the-contract-does-not-specify) Verify unspecified order list predicates. Issue 0026. accepted (coordinator answer).

- [P0009-1](PROPOSALS.md#p0009-1-report-the-outcome-of-each-token-refresh) Report the outcome of each token refresh. Issue 0009. accepted (coordinator answer).

- [P0007-1](PROPOSALS.md#p0007-1-retry-policy-for-uncertain-refresh-results) Retry policy for uncertain refresh results. Issue 0007. accepted (D0039).

## Refused
- [P0091-1](PROPOSALS.md#p0091-1-allow-one-read-to-select-all-invoice-fields) Allow one read to select all invoice fields. Issue 0091. refused (coordinator).
- [P0059-1](PROPOSALS.md#p0059-1-keep-current-mcp-labels-while-adding-english-labels) Keep current MCP labels while adding English labels. Issue 0059. refused.

## Withdrawn
