# MCP tool discovery

Send `tools/list` to `/mcp` with your Gateway credential. The list shows the tools you can use. The compact `read` schema lists the allowed root entities and the common query arguments. Each write entry lists its top-level arguments, required names, and annotations.

Use `tools/call` with `name` set to `describe` and one of these argument objects.

| Arguments | Result |
|---|---|
| `{"entity":"orders"}` | Input schema for `read` on `orders`, with fields, predicates, and permitted include paths. |
| `{"entity":"orders","relation":["items"]}` | Input schema for the `items` include on `orders`. |
| `{"tool":"create_order"}` | Input schema for `create_order`, with the allowed accounts and complete body, path, and query arguments. |

The result contains `input_schema` in `structuredContent` and in the JSON text content. Resolve `$ref` values against this schema. Use the schema to build and validate the next tool call. To read related records, use the `relation` and `fields` from an allowed `include` entry. An entity that is available only through a relation appears in the schema of a root that can include it. `x-relations` lists the direct relations of the selected entity, with their target, cardinality, and default limit. A `null` default means you must set a limit. The field schema marks detail-only fields under `x-detail-only`.

`describe` is read-only. An unknown read entity returns `invalid_arguments` and the permitted root entities. An unknown tool returns `schema unavailable`. Each write uses one account and an `idempotency_key`. Use the same key and arguments when you retry the same intended write.

## Read pages

Supply `fields` for a record read and for each include. For a root read with `count` or `sum`, omit `fields`. A root list or aggregate uses `limit: 10` by default. A known-ID read or to-one include uses `limit: 1`. Each collection include needs an explicit `limit`. A collection can return at most 25 rows, subject to the 100-row query budget.

Each page has `rows` and a boolean `has_more`. A root record list gives a `cursor` when `has_more` is true. Send the cursor with the same query to read the next root page. Each included collection has its own `rows` and `has_more`. To get more of an included collection, increase its `limit` within the query budget or add filters to the collection. To return only orders with at least one matching item, put `"match":true` on the `items` include. If an aggregate has too many groups, raise `limit` up to 25 or add a filter.

A `data_not_ready` error gives the requested data and the recommended wait in seconds. Retry the same request after that wait. Monetary values carry `amount` and `currency`. A monetary sum gives `amount` with two decimal places. A numeric field that represents a quantity, dimension or rate gives a decimal string.

## Live documents

Call `describe` with `{"tool":"read_document"}` to see the document kinds and accounts your credential can use. Call `read_document` with `kind`, `account` and `owner_id`. For `shipment_labels`, also give the parent `group_id`.

| `kind` | `owner_id` | Content |
|---|---|---|
| `invoice_xml` | Invoice ID | JSON text with `xml` and `cancellation_xml` when present |
| `invoice_link` | Invoice ID | JSON text with `link` |
| `invoice_proof` | Invoice ID | Embedded resource with a base64 `blob` and `mimeType` |
| `shipment_group_labels` | Shipment group ID | JSON text with `urls` |
| `shipment_labels` | Shipment ID | JSON text with `urls` |

For example, call `read_document` with `{"kind":"shipment_labels","account":"empresa_01","owner_id":9,"group_id":3}`. For invoice proof, you can add `"query":{"format":"pdf","layout":"P"}`. The schema lists all format and layout values.

Each call fetches the document from Olist. Invoice and shipping read grants apply per account. A missing owner or an unavailable kind returns `not_found` when the tool is available to the credential. The MCP result limit is 128 KiB after JSON encoding. Use the HTTP route for a larger file. It has its own upstream size limit. [HTTP document routes](replica-parity.md#live-document-routes)
