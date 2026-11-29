package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	ListReceivables        = "ListarContasReceberAction"
	GetReceivable          = "ObterContaReceberAction"
	GetReceivableMarkers   = "ObterMarcadoresContaReceberAction"
	receivableUpdateLayout = "2006-01-02 15:04:05"
)

// FinancialAccount describes the list and detail shapes for an Olist bill.
type FinancialAccount struct {
	Resource
	ListOperation, DetailOperation, MarkerOperation          string
	listFields, detailFields                                 []string
	detailContact, methodField, methodResource, methodColumn string
	hasBankNumber, trackDetailCheck                          bool
}

const financialListFields = "id situacao data dataVencimento historico valor numeroDocumento serieDocumento cliente saldo"
const financialDetailFields = "id situacao data dataVencimento dataCompetencia dataLiquidacao diaVencimento diaSemanaVencimento numeroDocumento serieDocumento ocorrencia quantidadeParcelas valor saldo juros multa valorPago categoria historico"

var ReceivableAccount = FinancialAccount{
	Resource: Receivables, ListOperation: ListReceivables, DetailOperation: GetReceivable, MarkerOperation: GetReceivableMarkers,
	listFields:    strings.Fields(financialListFields + " numeroBanco quantidadeParcelasAntecipadas dataAtualizacao"),
	detailFields:  strings.Fields(financialDetailFields + " numeroBanco taxa cliente formaRecebimento linkBoleto quantidadeParcelasAntecipadas"),
	detailContact: "cliente", methodField: "formaRecebimento", methodResource: "forma_recebimento", methodColumn: "receiving_method_id", hasBankNumber: true,
}

// The contract uses local Brasília time with no numeric offset.
var brasilia = func() *time.Location {
	location, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return location
}()

func FormatReceivableUpdate(t time.Time) string {
	return t.In(brasilia).Format(receivableUpdateLayout)
}

func receivableUpdatedAt(f fields) (*time.Time, error) {
	var value string
	if raw := f["dataAtualizacao"]; raw != nil && json.Unmarshal(raw, &value) != nil {
		return nil, errors.New("invalid receivable update timestamp")
	}
	if value == "" {
		return nil, nil
	}
	updated, err := time.ParseInLocation(receivableUpdateLayout, value, brasilia)
	if err != nil {
		return nil, errors.New("invalid receivable update timestamp")
	}
	return &updated, nil
}

func financialFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, errors.New("invalid financial account identity")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, errors.New("unknown financial account field")
		}
	}
	return f, f.id("id"), nil
}

func (r FinancialAccount) DecodePage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := financialFields(item, r.listFields)
		return id, err
	})
}

func (r FinancialAccount) Dependencies(body []byte) ([]Dependency, error) {
	f, _, err := financialFields(body, r.detailFields)
	if err != nil {
		return nil, err
	}
	deps := make([]Dependency, 0, 2)
	for _, pair := range []struct{ resource, field string }{{Contacts.Name, r.detailContact}, {r.methodResource, r.methodField}} {
		if id := ReferenceID(f[pair.field]); id > 0 {
			deps = append(deps, Dependency{Resource: pair.resource, ID: id})
		}
	}
	return deps, nil
}

func (r FinancialAccount) StorePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, refreshWithoutTimestamp bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	bank := r.bankNumberSQL()
	statement := fmt.Sprintf(`INSERT INTO %s AS c
 (account_id,olist_id,list_item,raw,list_revision,revision,olist_updated_at,detail_pending,contact_id,
  status,issue_date,due_date,document_number,document_series,value,balance%s)
 SELECT $1,$2,$3,$3,$4,$4,$5,true,$6,r->>'situacao',NULLIF(r->>'data','')::date,NULLIF(r->>'dataVencimento','')::date,
  r->>'numeroDocumento',r->>'serieDocumento',(r->>'valor')::numeric,(r->>'saldo')::numeric%s
 FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 list_item=excluded.list_item,list_revision=excluded.list_revision,
 raw=CASE WHEN c.revision < excluded.revision THEN excluded.raw ELSE c.raw END,
 revision=GREATEST(c.revision,excluded.revision),olist_updated_at=COALESCE(excluded.olist_updated_at,c.olist_updated_at),
 detail_pending=c.detail_pending OR (c.revision < excluded.revision AND
  (c.deleted_at IS NOT NULL OR c.list_item IS DISTINCT FROM excluded.list_item OR ($7 AND excluded.olist_updated_at IS NULL))),
 markers=CASE WHEN (c.deleted_at IS NOT NULL OR c.list_item IS DISTINCT FROM excluded.list_item OR ($7 AND excluded.olist_updated_at IS NULL))
  AND c.markers_revision < excluded.list_revision THEN NULL ELSE c.markers END,
 contact_id=excluded.contact_id,status=excluded.status,issue_date=excluded.issue_date,due_date=excluded.due_date,
 document_number=excluded.document_number,document_series=excluded.document_series%s,
 value=excluded.value,balance=excluded.balance,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0
 WHERE (c.deleted_at IS NULL OR c.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(c.list_revision,0),excluded.list_revision,c.olist_updated_at,excluded.olist_updated_at)`, r.Table(), bank.column, bank.value, bank.listAssignment)
	for i, body := range page.Items {
		f, id, err := financialFields(body, r.listFields)
		if err != nil {
			return err
		}
		updated, err := receivableUpdatedAt(f)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, f["cliente"], false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement,
			account, id, body, revision, updated, contact, refreshWithoutTimestamp); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r FinancialAccount) StoreDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := financialFields(body, r.detailFields)
	if err != nil || id != upstreamID {
		return errors.New("invalid financial account detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, f[r.detailContact], false)
	if err != nil {
		return err
	}
	category, err := StoreReference(ctx, tx, account, "categoria_receita_despesa", revision, f["categoria"], false)
	if err != nil {
		return err
	}
	method, err := StoreReference(ctx, tx, account, r.methodResource, revision, f[r.methodField], false)
	if err != nil {
		return err
	}
	bank := r.bankNumberSQL()
	checkColumn, checkValue, checkAssignment := "", "", ""
	if r.trackDetailCheck {
		checkColumn, checkValue = ",detail_checked_at", ",statement_timestamp()"
		checkAssignment = ",detail_checked_at=excluded.detail_checked_at"
	}
	statement := fmt.Sprintf(`INSERT INTO %s AS c
 (account_id,olist_id,detail,raw,revision,contact_id,revenue_expense_category_id,%s,
  status,issue_date,due_date,document_number,document_series,value,balance,paid_amount%s%s)
 SELECT $1,$2,$3,$3,$4,$5,$6,$7,r->>'situacao',NULLIF(r->>'data','')::date,NULLIF(r->>'dataVencimento','')::date,
  r->>'numeroDocumento',r->>'serieDocumento',(r->>'valor')::numeric,(r->>'saldo')::numeric,(r->>'valorPago')::numeric%s%s
 FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 detail_pending=false,contact_id=excluded.contact_id,revenue_expense_category_id=excluded.revenue_expense_category_id,
 %s=excluded.%s,paid_amount=excluded.paid_amount%s,
 status=CASE WHEN c.list_revision IS NULL THEN excluded.status ELSE c.status END,
 issue_date=CASE WHEN c.list_revision IS NULL THEN excluded.issue_date ELSE c.issue_date END,
 due_date=CASE WHEN c.list_revision IS NULL THEN excluded.due_date ELSE c.due_date END,
 document_number=CASE WHEN c.list_revision IS NULL THEN excluded.document_number ELSE c.document_number END,
 document_series=CASE WHEN c.list_revision IS NULL THEN excluded.document_series ELSE c.document_series END,
 value=CASE WHEN c.list_revision IS NULL THEN excluded.value ELSE c.value END,
 balance=CASE WHEN c.list_revision IS NULL THEN excluded.balance ELSE c.balance END%s
 WHERE replica.observation_is_current(c.revision,excluded.revision,c.olist_updated_at,excluded.olist_updated_at)`, r.Table(), r.methodColumn, bank.column, checkColumn, bank.value, checkValue, r.methodColumn, r.methodColumn, checkAssignment, bank.detailAssignment)
	_, err = tx.Exec(ctx, statement, account, id, body, revision, contact, category, method)
	return err
}

func (r FinancialAccount) StoreMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return r.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)")
}

type bankNumberSQL struct {
	column, value, listAssignment, detailAssignment string
}

func (r FinancialAccount) bankNumberSQL() bankNumberSQL {
	if !r.hasBankNumber {
		return bankNumberSQL{}
	}
	return bankNumberSQL{
		column: ",bank_number", value: ",r->>'numeroBanco'", listAssignment: ",bank_number=excluded.bank_number",
		detailAssignment: ",bank_number=CASE WHEN c.list_revision IS NULL THEN excluded.bank_number ELSE c.bank_number END",
	}
}
