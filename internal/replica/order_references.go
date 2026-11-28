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
		{"contato", "contato", f["cliente"]},
		{"transportador", "transportador", f["transportador"]},
		{"vendedor", "vendedor", f["vendedor"]},
		{"ecommerce", "ecommerce", f["ecommerce"]},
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
		reference{"deposito", "deposito", f["deposito"]},
		reference{"forma_envio", "forma_envio", freight["formaEnvio"]},
		reference{"forma_frete", "forma_frete", freight["formaFrete"]},
		reference{"lista_preco", "lista_preco", f["listaPreco"]},
		reference{"natureza_operacao", "natureza_operacao", f["naturezaOperacao"]},
		reference{"intermediador", "intermediador", f["intermediador"]},
		reference{"forma_recebimento", "forma_recebimento", payment["formaRecebimento"]},
		reference{"meio_pagamento", "meio_pagamento", payment["meioPagamento"]},
		reference{"categoria_receita_despesa", "categoria_receita_despesa", payment["categoria"]},
		reference{"nota_fiscal", "nota_fiscal", invoice},
	)
}

func storeOrderReferences(ctx context.Context, tx OrderTx, account string, f fields, revision int64, detail bool) (map[string]*int64, error) {
	refs := make(map[string]*int64)
	for _, ref := range orderReferences(f, detail) {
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

var referenceTables = map[string]bool{
	"contato": true, "produto": true, "transportador": true, "vendedor": true, "ecommerce": true,
	"deposito": true, "forma_envio": true, "forma_frete": true, "lista_preco": true,
	"natureza_operacao": true, "intermediador": true, "forma_recebimento": true,
	"meio_pagamento": true, "categoria_receita_despesa": true, "nota_fiscal": true,
}

// ReferenceID extracts the upstream identity from a referenced record.
func ReferenceID(body []byte) int64 {
	var f fields
	_ = json.Unmarshal(body, &f)
	return f.id("id")
}

// ReferenceLoaded reports whether an order dependency has a standalone detail.
func ReferenceLoaded(ctx context.Context, db OrderTx, account string, dep Dependency) (bool, error) {
	if !referenceTables[dep.Resource] {
		return false, errors.New("unknown order reference resource")
	}
	var loaded bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM replica."+dep.Resource+" WHERE account_id=$1 AND olist_id=$2 AND detail_loaded AND deleted_at IS NULL)", account, dep.ID).Scan(&loaded)
	return loaded, err
}

// ReferenceExists limits incremental updates to rows used by the order slice.
func ReferenceExists(ctx context.Context, db OrderTx, account string, dep Dependency) (bool, error) {
	if !referenceTables[dep.Resource] {
		return false, errors.New("unknown order reference resource")
	}
	var exists bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM replica."+dep.Resource+" WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL)", account, dep.ID).Scan(&exists)
	return exists, err
}

// StoreReference can fill an identity from an order or store a standalone
// record. An embedded observation cannot replace a standalone record.
func StoreReference(ctx context.Context, tx OrderTx, account, resource string, revision int64, body []byte, detail bool) (*int64, error) {
	if !referenceTables[resource] {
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
	columns, values, assignments := "", "", ""
	switch resource {
	case "contato":
		var timestamp string
		if json.Unmarshal(f["dataAtualizacao"], &timestamp) == nil {
			if parsed, err := time.Parse(time.RFC3339, timestamp); err == nil {
				updated = &parsed
			}
		}
		columns, values, assignments = ",codigo,cpf_cnpj", ",r->>'codigo',r->>'cpfCnpj'", ",codigo=excluded.codigo,cpf_cnpj=excluded.cpf_cnpj"
	case "produto":
		columns, values, assignments = ",sku", ",r->>'sku'", ",sku=excluded.sku"
	}
	table := "replica." + resource
	var id int64
	err := tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO %s AS r0 (account_id,olist_id,raw,revision,detail_loaded,nome,olist_updated_at%s)
 SELECT $1,$2,$3,$4,$5,COALESCE(r->>'nome',r->>'descricao'),$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 detail_loaded=excluded.detail_loaded,nome=excluded.nome,synced_at=excluded.synced_at,deleted_at=NULL,
 olist_updated_at=COALESCE(excluded.olist_updated_at,r0.olist_updated_at)%s
 WHERE (NOT r0.detail_loaded OR excluded.detail_loaded)
 AND replica.observation_is_current(r0.revision, excluded.revision, r0.olist_updated_at, excluded.olist_updated_at)
 RETURNING id`, table, columns, values, assignments), account, f.id("id"), body, revision, detail, updated).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "SELECT id FROM "+table+" WHERE account_id=$1 AND olist_id=$2", account, f.id("id")).Scan(&id)
	}
	return &id, err
}
