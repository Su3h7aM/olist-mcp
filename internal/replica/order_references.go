package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type reference struct {
	column, resource string
	body             json.RawMessage
}

func orderReferences(f fields, detail bool) []reference {
	refs := []reference{
		{"customer_id", "contato", f["cliente"]},
		{"carrier_id", "transportador", f["transportador"]},
		{"seller_id", "vendedor", f["vendedor"]},
		{"ecommerce_id", "ecommerce", f["ecommerce"]},
	}
	if !detail {
		return refs
	}
	freight, payment := f.nested("transportador"), f.nested("pagamento")
	invoice := f["notaFiscal"]
	if id := f.id("idNotaFiscal"); id > 0 && f.nested("notaFiscal").id("id") <= 0 {
		invoice, _ = json.Marshal(map[string]int64{"id": id})
	}
	return append(refs,
		reference{"deposit_id", "deposito", f["deposito"]},
		reference{"shipping_method_id", "forma_envio", freight["formaEnvio"]},
		reference{"freight_method_id", "forma_frete", freight["formaFrete"]},
		reference{"price_list_id", "lista_preco", f["listaPreco"]},
		reference{"transaction_type_id", "natureza_operacao", f["naturezaOperacao"]},
		reference{"intermediary_id", "intermediador", f["intermediador"]},
		reference{"receiving_method_id", "forma_recebimento", payment["formaRecebimento"]},
		reference{"payment_method_id", "meio_pagamento", payment["meioPagamento"]},
		reference{"revenue_expense_category_id", "categoria_receita_despesa", payment["categoria"]},
		reference{"invoice_id", "nota_fiscal", invoice},
	)
}

func storeOrderReferences(ctx context.Context, tx OrderTx, account string, references []reference, revision int64) (map[string]*int64, error) {
	refs := make(map[string]*int64)
	for _, ref := range references {
		id, err := StoreReference(ctx, tx, account, ref.resource, revision, ref.body, false)
		if err != nil {
			return nil, err
		}
		refs[ref.column] = id
	}
	return refs, nil
}

// Dependency identifies an upstream resource used by an order.
type Dependency struct {
	Resource string
	ID       int64
}

// OrderDependencies finds referenced rows with standalone detail operations.
func OrderDependencies(body []byte) ([]Dependency, error) {
	f, _, err := orderFields(body, detailFields)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	add := func(resource string, value json.RawMessage) {
		var row fields
		if json.Unmarshal(value, &row) != nil {
			return
		}
		dep := Dependency{resource, row.id("id")}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	for _, ref := range orderReferences(f, true) {
		add(ref.resource, ref.body)
	}
	var items []fields
	if data := f["itens"]; data != nil && json.Unmarshal(data, &items) != nil {
		return nil, errors.New("invalid order items")
	}
	for _, item := range items {
		add("produto", item["produto"])
	}
	return deps, nil
}

var referenceTables = map[string]string{
	Contacts.Name:               Contacts.tableName,
	Products.Name:               Products.tableName,
	"transportador":             "carriers",
	"vendedor":                  "sellers",
	"ecommerce":                 "ecommerce",
	"deposito":                  "deposits",
	"forma_envio":               "shipping_methods",
	"forma_frete":               "freight_methods",
	"lista_preco":               "price_lists",
	"natureza_operacao":         "transaction_types",
	"intermediador":             "intermediaries",
	"forma_recebimento":         "receiving_methods",
	"forma_pagamento":           "payment_types",
	"meio_pagamento":            "payment_methods",
	"categoria_receita_despesa": "revenue_expense_categories",
	"nota_fiscal":               "invoices",
}

// ReferenceID extracts the upstream identity from a referenced record.
func ReferenceID(body []byte) int64 {
	var f fields
	_ = json.Unmarshal(body, &f)
	return f.id("id")
}

// ReferenceLoaded reports whether an order dependency has a standalone detail.
func ReferenceLoaded(ctx context.Context, db OrderTx, account string, dep Dependency) (bool, error) {
	table, ok := referenceTables[dep.Resource]
	if !ok {
		return false, errors.New("unknown order reference resource")
	}
	var loaded bool
	guard := ""
	if dep.Resource == Contacts.Name || dep.Resource == Products.Name {
		guard = " AND NOT detail_pending AND missed_scans=0"
	}
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM replica."+table+" WHERE account_id=$1 AND olist_id=$2 AND detail_loaded AND deleted_at IS NULL"+guard+")", account, dep.ID).Scan(&loaded)
	return loaded, err
}

// StoreReference can fill an identity from an order or store a standalone
// record. An embedded observation cannot replace a standalone record.
func StoreReference(ctx context.Context, tx OrderTx, account, resource string, revision int64, body []byte, detail bool) (*int64, error) {
	tableName, ok := referenceTables[resource]
	if !ok {
		return nil, errors.New("unknown order reference resource")
	}
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		if detail {
			return nil, errors.New("invalid order reference")
		}
		return nil, nil
	}
	if detail {
		if err := lockOrders(ctx, tx, account); err != nil {
			return nil, err
		}
	}
	var updated *time.Time
	columns, values, assignments, guard := "", "", "", ""
	switch resource {
	case Contacts.Name:
		updated = referenceUpdatedAt(f, "dataAtualizacao")
		columns, values, assignments = ",code,tax_id", ",r->>'codigo',r->>'cpfCnpj'", ",code=excluded.code,tax_id=excluded.tax_id"
	case Products.Name:
		columns, values, assignments = ",sku", ",r->>'sku'", ",sku=excluded.sku"
	}
	if resource == Contacts.Name || resource == Products.Name {
		columns += ",detail"
		values += ",CASE WHEN $5 THEN r ELSE NULL END"
		assignments += ",detail=excluded.detail,detail_pending=CASE WHEN $5 THEN false ELSE r0.detail_pending END,missed_scans=CASE WHEN $5 THEN 0 ELSE r0.missed_scans END"
		guard = " AND ($5 OR r0.deleted_at IS NULL AND r0.list_revision IS NULL)"
	}
	table := "replica." + tableName
	var id int64
	err := tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO %s AS r0 (account_id,olist_id,raw,revision,detail_loaded,name,olist_updated_at%s)
 SELECT $1,$2,$3,$4,$5,COALESCE(r->>'nome',r->>'descricao'),$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 detail_loaded=excluded.detail_loaded,name=excluded.name,synced_at=excluded.synced_at,deleted_at=NULL,
 olist_updated_at=COALESCE(excluded.olist_updated_at,r0.olist_updated_at)%s
 WHERE (NOT r0.detail_loaded OR excluded.detail_loaded)
 AND replica.observation_is_current(r0.revision, excluded.revision, r0.olist_updated_at, excluded.olist_updated_at)%s
 RETURNING id`, table, columns, values, assignments, guard), account, f.id("id"), body, revision, detail, updated).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "SELECT id FROM "+table+" WHERE account_id=$1 AND olist_id=$2", account, f.id("id")).Scan(&id)
	}
	return &id, err
}
