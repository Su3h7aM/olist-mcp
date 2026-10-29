// Package replicaread is a read-only layer over the relational replica for
// the account tools. It serves the three public resources (products,
// customers and orders) from the main entity tables and the sync state from
// sync_progress. It never writes.
//
// Resource mapping: the public resource names used by the account tools map
// to replica tables and replicasync endpoint names as follows:
//
//	resource 	table    	endpoint (sync_progress.endpoint)
//	products 	products 	products (/produtos)
//	customers	contacts 	contacts (/contatos)
//	orders   	orders   	orders (/pedidos)
//
// Views: view is either "summary" or "full".
//
// Summary returns exactly the field names of the current summary contract
// in internal/mcpserver, keyed by the Olist field names used today. A key
// is present only when its value is non-NULL:
//
//	products:  id, sku, descricao, gtin, situacao, unidade, price.
//	            price is precos.preco in reais, rebuilt as
//	            float64(preco_cents) / 100.
//	customers: id, nome, cpfCnpj (from cpf_cnpj), email, telefone, situacao.
//	orders:    id, numeroPedido (from numero_pedido), data (from data, else
//	            data_criacao), situacao, cliente (an object holding id and,
//	            when the referenced contact names it, nome; absent when the
//	            order has no cliente_id), valorTotalPedido (from
//	            valor_total_pedido_cents / 100, else valor_text parsed as a
//	            number when possible, else kept verbatim).
//
// Full returns every column of the main table for the resource except
// account_id, which is request scope and never record data. Column values
// are returned as stored (money stays integer cents, timestamps stay TEXT);
// NULL columns are present with a nil value. Child tables are left out:
//
//	products: product_seo_keywords, product_cost_history,
//	            product_suppliers, product_variations, variation_grades,
//	            product_kit_items, product_production_items,
//	            product_production_steps, product_attachments, product_tags.
//	customers (contacts): contact_persons, contact_type_links.
//	orders: order_items, order_installments, order_integrated_payments,
//	            order_markers.
//
// Ordering and pagination: rows are ordered by remote id ascending
// (numeric). Page applies limit and offset and reports HasMore exactly by
// fetching one row past the page; Page also echoes the effective Limit and
// Offset. Row.RemoteID is the integer id rendered as a string and
// Row.ObservedAt is the row's synced_at timestamp (RFC 3339 as written by
// the ingest writers).
//
// Coverage: Coverage reports the sync_progress row for the account and the
// resource's endpoint name. Status is "pending" when no progress row exists
// yet, otherwise the stored state (pending, running, paused, done or
// error). LastSuccessAt is empty when the row carries none. Complete is
// true only when the stored state is "done", the replica's marker for a
// fully synced endpoint.
//
// Account isolation: every query filters by account_id and every returned
// row belongs to the requested account. An empty account is rejected.
package replicaread
