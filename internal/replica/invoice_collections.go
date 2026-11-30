package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type invoiceCollection struct {
	ResourceSpec
	key        string
	references []invoiceReference
}

var invoiceCollections = []invoiceCollection{
	{
		key: "parcelas",
		ResourceSpec: ResourceSpec{Resource: Resource{Name: "invoice_installments"}, Parent: invoices,
			Relations: []ResourceRelation{{"invoice_id", invoices}}, typedFields: []typedField{
				{column: "days", detailPath: "dias", cast: "bigint"},
				{column: "date", detailPath: "data", cast: "date"},
				{column: "amount", detailPath: "valor", cast: "numeric", money: true},
				{column: "notes", detailPath: "observacoes"},
			}},
		references: []invoiceReference{
			{ResourceRelation{"payment_type_id", paymentTypes}, "idFormaPagamento", false},
			{ResourceRelation{"payment_method_id", paymentMethods}, "idMeioPagamento", false},
		},
	},
	{
		key: "pagamentosIntegrados",
		ResourceSpec: ResourceSpec{Resource: Resource{Name: "invoice_integrated_payments"}, Parent: invoices,
			Relations: []ResourceRelation{{"invoice_id", invoices}}, typedFields: []typedField{
				{column: "amount", detailPath: "valor", cast: "numeric", money: true},
				{column: "payment_type", detailPath: "tipoPagamento", cast: "bigint"},
				{column: "intermediary_cnpj", detailPath: "cnpjIntermediador"},
				{column: "authorization_code", detailPath: "codigoAutorizacao"},
				{column: "card_brand_code", detailPath: "codigoBandeira", cast: "bigint"},
			}},
	},
}

func (c invoiceCollection) store(ctx context.Context, tx Tx, account string, parent, revision int64, raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	bodies, err := collectionOf(raw, nil)
	if err != nil {
		return err
	}
	if !bodies.Present() {
		return nil
	}
	typed := projectFields(c.typedFields, true, "p", "raw")
	var columns, values, assignments strings.Builder
	for i, ref := range c.references {
		columns.WriteString("," + ref.Column)
		fmt.Fprintf(&values, ",$%d", i+6)
		assignments.WriteString("," + referenceAssignment("p", ref.Column, "raw", ref.key))
	}
	statement := `INSERT INTO ` + c.Table() + ` AS p
 (account_id,invoice_id,ordinal,raw,revision` + typed.columns + columns.String() + `)
 SELECT $1,$2,$3,r,$5` + typed.values + values.String() + ` FROM (SELECT $4::jsonb r) item
 ON CONFLICT (invoice_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + typed.assignments + assignments.String() + `
 WHERE replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)`
	for ordinal, body := range bodies.Rows() {
		var entry fields
		if json.Unmarshal(body, &entry) != nil || entry == nil {
			return telemetry.NewCause("invalid invoice collection entry")
		}
		args := []any{account, parent, ordinal, body, revision}
		for _, ref := range c.references {
			value, err := olistReference(entry[ref.key])
			if err != nil {
				return err
			}
			target, err := StoreReference(ctx, tx, account, ref.Target.Name, revision, value, false)
			if err != nil {
				return err
			}
			args = append(args, target)
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			return err
		}
	}
	return reconcileInvoiceChildren(ctx, tx, account, parent, revision, c.Resource)
}
