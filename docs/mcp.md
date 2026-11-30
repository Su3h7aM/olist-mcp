# MCP tool discovery

Send `tools/list` to `/mcp` with your Gateway credential. The list shows the tools you can use. The compact `read` schema lists the allowed root entities and the common query arguments. Each write entry lists its top-level arguments, required names, and annotations.

Use `tools/call` with `name` set to `describe` and one of these argument objects.

| Arguments | Result |
|---|---|
| `{"entity":"orders"}` | Input schema for `read` on `orders`, with fields, predicates, and permitted include paths. |
| `{"tool":"create_order"}` | Input schema for `create_order`, with the allowed accounts and complete body, path, and query arguments. |

The result contains `input_schema` in `structuredContent` and in the JSON text content. Resolve `$ref` values against this schema. Use the schema to build and validate the next tool call. To read related records, use the `relation` and `fields` from an allowed `include` entry. An entity that is available only through a relation appears in the schema of a root that can include it.

`describe` is read-only. Unknown or unavailable names return `schema unavailable`. The Gateway checks read arguments, permissions and query limits on each call. Each write uses one account and an `idempotency_key`. Use the same key and arguments when you retry the same intended write. If a call reports invalid arguments, use `describe` to get the full schema for that entity or tool.
