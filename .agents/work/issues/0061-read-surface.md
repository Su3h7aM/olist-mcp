# 0061: The MCP read surface is derived from the resource descriptors

- status: open
- agent: -
- branch: issue/0061-read-surface
- depends-on: 0059, 0060
- touches: internal/mcp, internal/query, internal/labels, tests, .agents/skills (if a rule is needed)
- docs: ARCH.md (MCP), .agents/DECISIONS.md (D0062, D0063)

## Goal

The MCP read surface is the front door for agents and it covers 3 of 31 resources: 11 hand-written tools (search, count, get, and two relation tools) for orders, contacts and products, out of 232 documented operations and a replica that already holds receivables and payables. It duplicates each rule twice (replica and read-through), requires Olist codes as input, returns raw Portuguese bodies for a detail, renames fields only in list rows, and asks the caller to keep a cursor per account.

The resource descriptor (0060) and the vocabulary (0059) make the surface generable. This issue replaces the hand-written tools with the generated ones.

## Acceptance criteria

- [ ] Tool registration comes from the descriptors: adding a resource registers its tool, and no file outside the descriptor and the vocabulary changes. The 11 hand-written read tools and the two relation tools are deleted.
- [ ] One read tool per top-level documented resource (31 today), named \`read_<resource>\`; \`id\` reads one full record; \`group_by\` and \`metrics\` return aggregate rows; the description states these three uses.
- [ ] Every filter property is a documented filter of that resource, typed, with the enum from the vocabulary. A filter that does not belong to the resource cannot be expressed. Ranges are \`*_from\`/\`*_to\`.
- [ ] One result envelope for every tool: \`shape\` (\`rows\`, \`record\`, \`aggregate\`), \`accounts[]\` with \`rows\`, \`complete\`, \`error\`, one opaque \`cursor\` for the whole call, and \`total\` where the replica knows it. No Olist code, table name, replica state or Gateway term reaches the client (D0058, D0063).
- [ ] The tool list shows only what the credential grants, and the discovery check stays separate from the execution decision (see the review, finding 11).
- [ ] The 20-question corpus exists as a test fixture (overdue receivables, orders of a customer in a period, low stock, invoice by number, payables due next week, contact types, aggregate per seller, one record by id, a filter that does not exist, a cross-account aggregate). It runs against the surface and records: one obvious tool per question, schema bytes loaded, wrong-filter attempts. The same corpus runs against the per-family rendering.
- [ ] The chosen surface (per resource or per family) is recorded with those numbers in the issue log and in the decision file, before the surface is frozen.
- [ ] Tests: schema snapshot per resource, validation rejects an unknown filter and an out-of-enum value, cursor round trip across pages and accounts, every tool answers with an empty replica and with a full one.

## Notes

- Read \`.agents/scratch/review-2026-11-29/REVIEW.md\` and \`SURFACE-A-vs-C.md\` before you start.
- The per-family rendering is a projection of the same descriptors (one \`oneOf\` branch per resource, \`resource\` as \`const\`). Do not write it twice.
- Do not add a tool that lists or searches tools.

## Log

## Follow-ups

## Result
