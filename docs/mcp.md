# MCP tool discovery

Send `tools/list` to `/mcp` with your Gateway credential. The list shows the tools you can use. The compact `read` schema lists the allowed root entities and the common query arguments. Each write entry lists its top-level arguments, required names, and annotations.

Use `tools/call` with `name` set to `describe` and one of these argument objects.

| Arguments | Result |
|---|---|
| `{"entity":"orders"}` | Input schema for `read` on `orders`, with fields, predicates, and permitted include paths. |
| `{"tool":"create_order"}` | Input schema for `create_order`, with the allowed accounts and complete body, path, and query arguments. |

The result contains `input_schema` in `structuredContent` and in the JSON text content. Resolve `$ref` values against this schema. Use the schema to build and validate the next tool call. To read related records, use the `relation` and `fields` from an allowed `include` entry. An entity that is available only through a relation appears in the schema of a root that can include it.

`describe` is read-only. Unknown or unavailable names return `schema unavailable`. The Gateway checks read arguments, permissions and query limits on each call. Each write uses one account and an `idempotency_key`. Use the same key and arguments when you retry the same intended write. If a call reports invalid arguments, use `describe` to get the full schema for that entity or tool.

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
