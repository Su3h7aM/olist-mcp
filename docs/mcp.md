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

Supply `fields` for a record read and for each include. For a root read with `count` or `sum`, omit `fields`. A root list or aggregate uses `limit: 10` by default. A list can return up to 25 records. An aggregate can return up to 75 groups. A known-ID read or to-one include uses `limit: 1`. Each collection include needs an explicit limit of up to 25 rows. The query budget is 100 rows, including the extra row that checks for another page.

Each page has `rows` and a boolean `has_more`. A root list or aggregate gives a `cursor` when `has_more` is true. Send it with the same query and omit `offset`. An `invalid_cursor` error means you must start again without the cursor. Each included collection has its own `rows` and `has_more`. To get more of an included collection, increase its limit within the query budget or add collection filters. To return only orders with at least one matching item, put `"match":true` on the `items` include.

Use `order_by: [{"field":"created_at","direction":"desc"}]` to sort an order list by date. The entity schema lists sortable date and timestamp fields. Use `asc` or `desc`. Null dates come last. The account and record ID break ties. Omit `order_by` for a read with `id`.

To group by a calendar period, use an object in `group_by`. For example, `group_by: [{"field":"created_at","period":"month"},"status"]` groups by order month and status for each account. The supported periods are `day`, `week`, and `month`. The Gateway converts timestamps to `America/Sao_Paulo` before grouping. Weeks start on Monday. The group contains the start date as `YYYY-MM-DD` under the field name. Groups sort by account and the group fields, with nulls last. To rank groups by a selected metric, use `order_by: [{"metric":"sum","field":"amount","direction":"desc"}]` or `order_by: [{"metric":"count","direction":"desc"}]`. The group keys break ties.

Set `total: true` to get the number of matching records or groups before the cursor, offset and limit. The `total` is present even when the page is empty. `count: true` gives a count of records within each group.

For a read within a date range, use `eq`, `in`, or both `gte` and `lte` on a supported list date. Date bounds include both ends. For example, use `created_at` on orders or `issue_date` on invoices. These requests can return results while other dates are still loading. If the range is not ready in one of the selected accounts, narrow the date range or retry after `retry_after` seconds.

A `data_not_ready` error gives the requested data and the recommended wait in seconds. Retry the same request after that wait. Monetary values carry `amount` and `currency`. A monetary sum gives `amount` with two decimal places. A numeric field that represents a quantity, dimension or rate gives a decimal string.

## Relation dimensions

Use a path from `x-dimensions` in the `where` or `group_by` arguments. Each path follows one or more to-one relations. `group_by` works without an `include`. Account grants and fixed filters apply at each step.

For example, `{"entity":"orders","accounts":["empresa_01"],"group_by":["seller.id"],"count":true}` groups orders by seller. An ID group gives an object such as `"seller.id":{"id":17,"label":"North"}`. Category IDs give the category path as the label for product categories. A label change keeps the same group ID.

For several accounts, use `customer.tax_id`, `seller.cpf` or `product.sku` to identify the related record. `seller.tax_id` also selects the seller CPF. Send CPF and CNPJ values as strings of digits. Send SKUs with their original case and leading zeros. An Olist ID filter or group requires one account. The response gives each account its own groups. If multiple records in one account share a key, the group includes the facts for all of those records.

An absent reference, an excluded target, or a target with a missing business key gives a null group. A predicate on a dimension with a null value matches no records. If the Gateway cannot verify a populated reference, `data_not_ready` names the path.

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
