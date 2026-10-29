// Package replicaingest maps Olist read-API payloads for the product and
// contact slice of the replica and writes them into the replica database.
//
// Covered endpoints: /produtos (list item and detail),
// /produtos/{id}/custos (product_cost_history), /estoque (list item,
// stock_balance with one row per deposit), /contatos (list item and detail
// with contact_persons and contact_type_links).
//
// Every JSON field name used here comes from /tmp/swagger.json
// (components.schemas, $ref resolved by hand) or docs/replica-schema.md.
// Fields that are unknown, undocumented, derived, or unparseable are never
// stored; their names are collected in Result.Skipped so the lead can see
// drift. Enum values outside the schema CHECK lists are rejected with an
// error and nothing is written. Timestamps go through
// replica.ParseTimestamp; money becomes INTEGER cents (NULL when missing
// or unparseable, never 0); quantities stay REAL.
package replicaingest
