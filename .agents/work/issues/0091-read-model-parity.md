# 0091: The typed read exposes every replicated column and relation

- status: done
- agent: agent-6
- branch: issue/0091-read-model-parity
- depends-on: 0074, 0085
- touches: internal/query (read model, descriptors, schema), internal/replica (an exported read-only view of the registry field and relation data), internal/vocabulary (only rows a public name needs), tests
- docs: ARCH.md (MCP; coordinator)

## Goal

Checked on the pilot after 0085 (coordinator, 2026-11-29). The typed MCP `read` tool lists 26 entities, but only orders, contacts and products have hand-written fields. Every other entity exposes only `id` and no relation: receivables, payables, invoices, sellers, deposits, financial and bank accounts, categories, users, services, CRM, cash, bank statements, the catalogue lookups, brands, tags. Contacts lack the 25 columns of 0083. Two entity names are not plain (`crm_records/stages`, `contacts/types`). The replica has the data; the agent cannot ask for it. D0064: field, relation and enum names come from the generated schema, not from hand-written lists.

## Acceptance criteria

- [x] Every entity of the read model takes its fields from the registry (`typedFields` and the typed columns of its table) and its relations from `ResourceSpec.Relations` and the child tables (D0067), with public names from the vocabulary. A new parity group needs no edit in `internal/query` for its columns and relations to appear. The hand-written descriptors of orders, contacts and products are replaced by the same mechanism, or reduced to the data that the registry cannot give (money currency, enum vocabulary, derived fields such as `document_url`), with no duplicated field list.
- [x] Types map once: numeric money and quantities, dates, timestamps, enums with their vocabulary slug set, jsonb sub-objects (for example addresses) either as typed nested fields or excluded with a reason.
- [x] Entity names are plain English names from the vocabulary (`crm_stages`, `crm_subjects`, `contact_types`, ...), checked by a test.
- [x] Each relation and filter field is index-backed or the compiler refuses it before SQL (the existing index obligation); a test lists every exposed relation with its index.
- [x] The schema stays within the MCP size the clients accept: measure the `tools/list` size per credential before and after, and state it in the log. If it grows beyond about 150 KB for a full grant, propose a split in `.agents/PROPOSALS.md` before you build one.
- [x] Integration tests: all fields of each entity read on fake data (two requests for invoices as approved by the coordinator); one relation read per relation kind (parent, child, reference); module grants still cut the schema.
- [x] `mise run gate` and `mise run integration` green.

## Log

- Read the registry and table metadata together. The table vocabulary supplies plain English entity names. The relation vocabulary supplies relation names when it identifies the role. The registry foreign key and reviewed table names supply names for links with no separate route.
- The replica schema supplies the scalar types and index keys. Money uses a decimal string and BRL. Quantities use decimal strings. Dates and timestamps use JSON date and time strings. The vocabulary supplies enum slugs for both raw codes and stored slugs. JSONB objects and arrays, including contact addresses and markers, are excluded until they have reviewed nested names and types. Raw bodies, internal IDs and replica bookkeeping stay outside the read model.
- Migration 039 adds predicate indexes for Orders status and number, Contacts code and Products description. It grants the read role access to the two existing contact links. It also records the last complete receipt observation on the parent, including a proven empty list. A stale or absent receipt observation makes a known-ID read load the receipts through the normal recorder.
- The full read grant across six accounts grew from 40,702 to 114,284 bytes. The Orders-only grant on one account grew from 4,100 to 10,539 bytes. `TestGatewayMCP` measures the entire MCP `tools/list` response. Shared schema definitions keep the measured full grant below 150 KB.
- Baseline source and registry references from XERJ: `olistmcp-src internal/query/descriptor.go:132` and `internal/query/read_model.go:95` (8fa47eeb), `internal/replica/registry.go:106` (8fa47eeb), `internal/replica/relation_schema.go:22` (8fa47eeb), and `internal/replica/registry_f.go:48` and `internal/replica/invoice_fields.go:3` (fc177bb8).
- Contract references from XERJ: `olist-api olist-api-v3/schemas/ItemPedidoResponseModel.md:1` and `olist-api-v3/schemas/ListagemNotaFiscalModelResponse.md:1` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- The coordinator refused P0091-1 and accepted the batched invoice test. The invoice has 90 fields. D0066 permits 79 fields in one root read, so the integration test covers invoices in two requests. The other 41 entities were covered in one request each. The fixture also proves parent, child and reference reads, and lists all 58 indexed foreign keys.

- Each enum scope is part of its typed field declaration. Invoice SQL and the custom enum writers use that declaration to store slugs. Custom writers retain their existing observation guards. XERJ references: `olistmcp-src internal/replica/registry_f.go:69`, `internal/replica/foundations.go:34` and `internal/replica/typed_fields.go:51` (`b57201c1`).
- Gate and full integration passed after rebase onto `b57201c1`. The full integration suite took 272 seconds. The discovery measurements were confirmed on the same base. After the review changes, the gate and full integration suite passed again on the same base. Integration took 270 seconds. A comparison with the first implementation confirmed that all 40 enum columns kept their scopes and storage formats.

## Follow-ups

- Retest discovery size and parity when the remaining parallel registry groups merge.

## Result

The MCP `read` tool uses the registered replica model. Existing filters continue to use indexed typed columns. The full-grant schema lists plain English entity names and each credential sees only its granted modules and accounts.
