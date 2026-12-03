# MCP tool discovery

Send `tools/list` to `/mcp` with your Gateway credential. The list shows the tools you can use. The compact `read` schema lists the allowed root entities and the common query arguments. Each write entry lists its top-level arguments, required names, and annotations. Call `describe` for the full types and constraints of every write argument.

Use `tools/call` with `name` set to `describe` and one of these argument objects.

| Arguments | Result |
|---|---|
| `{"entity":"orders"}` | Input schema for `read` on `orders`, with fields, predicates, and a map of direct relations. |
| `{"entity":"orders","relation":["items","product"]}` | Input schema for the `product` include inside `items`, with its direct relations. |
| `{"tool":"create_order"}` | Input schema for `create_order`, with the allowed accounts and complete body, path, and query arguments. |

The result contains `input_schema` in `structuredContent` and in the JSON text content. Resolve `$ref` values against this schema. For a read entity or include, `relations` gives the permitted direct relation names, their `target`, their `cardinality` (`one` or `many`), and their `default_limit`. Follow the map one relation at a time. To get the fields and filters for an include, call `describe` with the path from the root. The path must be available in at least one account you can read. Use a common account when you call `read` with the path.

The `fields.items.anyOf` entries group field names by `x-type`. `x-detail-only: true` marks a group that needs detail data. In `where.items.oneOf`, find the branch whose `properties.field.enum` contains your field. The branch gives the allowed operators and the schema for each filter value, including its format when applicable. `x-enum-values` lists the possible slugs for an enum field that has no filter.

`describe` is read-only. An unavailable read entity or relation path returns `invalid_arguments`. The error for an unavailable entity includes the permitted root entities. An unavailable tool returns `schema unavailable`. Each write uses one account and an `idempotency_key`. Use the same key and arguments when you retry the same intended write.

## Read pages

Supply `fields` for a record read and for each include. For a root read with `count` or `sum`, omit `fields`. A root list or aggregate uses `limit: 10` by default. A list can return up to 25 records. An aggregate can return up to 75 groups. A known-ID read or to-one include uses `limit: 1`. A collection include uses `limit: 10` by default and accepts up to 25 rows. The query budget is 100 rows, including the extra rows that check for another page. If the default exceeds the budget, set a smaller limit on the root or the include.

Each page has `rows` and a boolean `has_more`. A root list or aggregate gives a `cursor` when `has_more` is true. Send it with the same query and omit `offset`. A cursor expires when the data or membership of the root resource or a related resource changes, or when the query needs a different coverage proof. It also expires when the read access of a selected account changes (a module gains or loses read, or a read fixed filter changes), and every cursor from a release before module levels is invalid, so start pagination again. Repeated observations with the same values and whole-list membership keep the cursor valid. An `invalid_cursor` error means you must start again without the cursor. Each included collection has its own `rows` and `has_more`. To get more of an included collection, increase its limit within the query budget or add collection filters. To return only orders with at least one matching item, put `"match":true` on the `items` include.

Use `order_by: [{"field":"created_at","direction":"desc"}]` to sort an order list by date. The entity schema lists sortable date and timestamp fields. Use `asc` or `desc`. Null dates come last. The account and record ID break ties. Omit `order_by` for a read with `id`.

To group by a calendar period, use an object in `group_by`. For example, `group_by: [{"field":"created_at","period":"month"},"status"]` groups by order month and status for each account. The supported periods are `day`, `week`, and `month`. The Gateway converts timestamps to `America/Sao_Paulo` before grouping. Weeks start on Monday. The group contains the start date as `YYYY-MM-DD` under the field name. Groups sort by account and the group fields, with nulls last. To rank groups by a selected metric, use `order_by: [{"metric":"sum","field":"amount","direction":"desc"}]` or `order_by: [{"metric":"count","direction":"desc"}]`. The group keys break ties.

Set `total: true` to get the number of matching records or groups before the cursor, offset and limit. The `total` is present even when the page is empty. `count: true` gives a count of records within each group.

For a read within a date range, use `eq`, `in`, or both `gte` and `lte` on a supported list date. Date bounds include both ends. For example, use `created_at` on orders or `issue_date` on invoices. These requests can return results while other dates are still loading. If the range is not ready in one of the selected accounts, narrow the date range or retry after `retry_after` seconds.

A `data_not_ready` error gives the requested data and the recommended wait in seconds. Retry the same request after that wait. Monetary values carry `amount` and `currency`. A monetary sum gives `amount` with two decimal places. A numeric field that represents a quantity, dimension or rate gives a decimal string.

## Relation dimensions

Use a path from the `dimensions` map in `where` or in a root `group_by`. Each entry gives the field type and, when applicable, the label field and the business key field. To use the business key, replace the last part of the path with `business_key`. Find the allowed operators, value formats, and calendar periods in `input_schema`. Select one account for a field marked `x-single-account` in the predicate enum or `single_account` in the dimension entry. Each path follows one or more to-one relations. `group_by` works without an `include`. Account grants and fixed filters apply at each step.

For example, `{"entity":"orders","accounts":["empresa_01"],"group_by":["seller.id"],"count":true}` groups orders by seller. An ID group gives an object such as `"seller.id":{"id":17,"label":"North"}`. Category IDs give the category path as the label for product categories. A label change keeps the same group ID.

For several accounts, use `customer.tax_id`, `seller.cpf` or `product.sku` to identify the related record. `seller.tax_id` also selects the seller CPF. Send CPF and CNPJ values as strings of digits. Send SKUs with their original case and leading zeros. An Olist ID filter or group requires one account. The response gives each account its own groups. If multiple records in one account share a key, the group includes the facts for all of those records.

An absent reference, an excluded target, or a target with a missing business key gives a null group. A predicate on a dimension with a null value matches no records. If the Gateway cannot verify a populated reference, `data_not_ready` names the path.

## Order items

Use `order_items` for a list or aggregate under your Orders read grant. Fixed filters on orders also apply to their items. Use `order.created_at` for a date range or a record sort. The account, order ID and item position break sort ties. An order with an observed empty item list contributes zero rows. If an eligible order is still missing its item list, the call returns `data_not_ready` and names the `items` relation.

Use `order.status`, `order.seller.cpf`, `order.customer.tax_id` or `product.sku` in `where` and `group_by`. With one account, you can also use `product.id`. The related resource grants also apply. `quantity` is a decimal string. `unit_price` and `line_total` carry BRL amounts. Each line total is quantity times unit price before order discounts. A line total is null if the quantity or unit price is missing.

This read returns up to five October product groups in quantity order. Each group belongs to one account. If several accounts have the same SKU, the response gives a separate group for each account.

```json
{
  "entity": "order_items",
  "accounts": ["empresa_01", "empresa_02"],
  "where": [
    {"field": "order.created_at", "operator": "gte", "values": ["2026-10-01"]},
    {"field": "order.created_at", "operator": "lte", "values": ["2026-10-31"]}
  ],
  "group_by": ["product.sku"],
  "sum": ["quantity", "line_total"],
  "order_by": [{"metric": "sum", "field": "quantity", "direction": "desc"}],
  "limit": 5
}
```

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
