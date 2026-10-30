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
// Full rebuilds the Olist detail object that GET returns for the resource
// (GET /produtos/{id}, GET /contatos/{id}, GET /pedidos/{idPedido}), with
// the same keys, nesting and value types: money stored as integer cents
// comes back as JSON numbers in reais, stored 0/1 flags come back as JSON
// booleans, and stored timestamps come back verbatim. A key is present only
// when its column or child row is stored; empty arrays and empty objects
// are omitted because the writer stores nothing for them. Internal columns
// (account_id, detail_state, is_stub, synced_at, list_seen_at,
// detail_synced_at, deleted_at) never appear, and money never appears as
// integer cents. Child tables are rebuilt in stable order (by position, id
// or recorded date):
//
//	products: precos, estoque, dimensoes (with embalagem), seo (with
//	            keywords[]), tributacao, fornecedores[], variacoes[] (each
//	            with precos, estoque and grade[]), kit[], producao (etapas[]
//	            and produtos[]), anexos[], tags[], custos[].
//	customers (contacts): endereco, enderecoCobranca, vendedor ({id}),
//	            contatos[], tipos[] (each with the name stored on the
//	            contact_types row).
//	orders: cliente, vendedor, deposito, intermediador, listaPreco and
//	            naturezaOperacao ({id}); ecommerce and transportador (with
//	            their stored fields); enderecoEntrega; notaFiscal (with its
//	            stored fields); pagamento (with parcelas[]); itens[];
//	            pagamentosIntegrados[]; marcadores[].
//
// Fields the writer does not store cannot come back and stay absent: the
// display names behind bare id references (categoria.nome,
// categoria.caminhoCompleto, marca.nome, produtoPai details beyond id,
// kit/producao produto details beyond id, vendedor.nome, ecommerce.nome and
// canalVenda, transportador/forma/categoria/meio names), the orders
// list-only valor and dataCriacao columns, and any detail key the payload
// never carried.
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
