# 0046: MCP contact tools named "contacts"

- status: ready
- agent: -
- branch: issue/0046-mcp-contact-names
- depends-on: 0044
- touches: internal/mcp, internal/labels (if words come from there), tests/integration, docs that name the tools
- docs: README (if it lists tools)

## Goal
P0044-1 (accepted). The MCP tools `search_customers`, `count_customers` and `get_customer` read every Olist contact (customers, suppliers and others), not only customers. The dashboard calls the resource "Contacts" from `replica.Resource.Label`. Give the MCP the same name before the first release, while no client depends on the tool names.

## Acceptance criteria
- [ ] The tools are `search_contacts`, `count_contacts` and `get_contact`; titles and descriptions say "contacts" and take the resource word from the shared label, not from a second copy.
- [ ] Descriptions tell the agent how to narrow to customers or suppliers when the contract allows it (check the `olist-api` contract for a type field or filter; never invent one).
- [ ] No old names remain in code, tests, docs or grant filtering.
- [ ] Gate and integration green.

## Log

## Follow-ups

## Result
