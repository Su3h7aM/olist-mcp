# 0046: MCP contact tools named "contacts"

- status: done
- agent: agent-2
- branch: issue/0046-mcp-contact-names
- depends-on: 0044
- touches: internal/mcp, internal/query, tests/integration
- docs: README (if it lists tools)

## Goal
P0044-1 (accepted). The MCP contact tools read customers, suppliers and other Olist contacts. The dashboard calls the resource "Contacts" from `replica.Resource.Label`. Give the MCP the same name before the first release, while no client depends on the tool names.

## Acceptance criteria
- [x] The tools are `search_contacts`, `count_contacts` and `get_contact`; titles and descriptions say "contacts" and take the resource word from the shared label, not from a second copy.
- [x] Descriptions tell agents to filter the HTTP contact list by `tipos[].descricao` to identify customers or suppliers.
- [x] The old names are absent from active code, tests, documentation and grant filtering. The accepted proposal records the earlier names.
- [x] Gate and integration green.

## Log

- The OpenAPI operation `GET /contatos` has no contact type query parameter. `ListagemContatoModelResponse` and `ObterContatoModelResponse` expose `tipos`. Each entry has `id` and `descricao` in `TipoContatoModel`. The tool descriptions point to the HTTP list response for type selection.
- The query resource now uses the contact name. Its operation IDs and filters still enforce the same grants.

## Follow-ups

## Result

The MCP lists and calls `search_contacts`, `count_contacts` and `get_contact`. Their titles and descriptions use the shared replica label. The integration tests cover tool discovery, calls, grants and sync coverage. `mise run gate` and `mise run integration` passed.
