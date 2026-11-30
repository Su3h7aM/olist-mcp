package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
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
}

const financialListFields = "id situacao data dataVencimento historico valor numeroDocumento serieDocumento cliente saldo"
const financialDetailFields = "id situacao data dataVencimento dataCompetencia dataLiquidacao diaVencimento diaSemanaVencimento numeroDocumento serieDocumento ocorrencia quantidadeParcelas valor saldo juros multa valorPago categoria historico"

var ReceivableAccount = FinancialAccount{
	Resource: Receivables, ListOperation: ListReceivables, DetailOperation: GetReceivable, MarkerOperation: GetReceivableMarkers,
	listFields:    strings.Fields(financialListFields + " numeroBanco quantidadeParcelasAntecipadas dataAtualizacao"),
	detailFields:  strings.Fields(financialDetailFields + " numeroBanco taxa cliente formaRecebimento linkBoleto quantidadeParcelasAntecipadas"),
	detailContact: "cliente", methodField: "formaRecebimento", methodResource: receivingMethods.Name, methodColumn: "receiving_method_id",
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
		return nil, telemetry.NewCause("invalid receivable update timestamp")
	}
	if value == "" {
		return nil, nil
	}
	updated, err := time.ParseInLocation(receivableUpdateLayout, value, brasilia)
	if err != nil {
		return nil, telemetry.NewCause("invalid receivable update timestamp")
	}
	return &updated, nil
}

func financialFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid financial account identity")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, telemetry.NewCause("unknown financial account field")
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

var financialListContact = payloadRelation{ResourceRelation{"contact_id", Contacts}, "cliente", true}

func (r FinancialAccount) StorePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := r.typedProjection(false, "c", "list_item")
	changed := "(c.deleted_at IS NOT NULL OR c.list_item IS DISTINCT FROM excluded.list_item)"
	statement := fmt.Sprintf(`INSERT INTO %s AS c
 (account_id,olist_id,list_item,raw,list_revision,revision,olist_updated_at,detail_pending,%s%s)
 SELECT $1,$2,$3,$3,$4,$4,$5,true,$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 list_item=excluded.list_item,list_revision=excluded.list_revision,
 raw=CASE WHEN c.detail IS NULL THEN excluded.raw ELSE c.raw END,
 revision=GREATEST(c.revision,excluded.revision),olist_updated_at=COALESCE(excluded.olist_updated_at,c.olist_updated_at),
 detail_pending=c.detail_pending OR (c.revision < excluded.revision AND %s),
 markers=CASE WHEN %s AND c.markers_revision < excluded.list_revision THEN NULL ELSE c.markers END,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,%s%s
 WHERE (c.deleted_at IS NULL OR c.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(c.list_revision,0),excluded.list_revision,c.olist_updated_at,excluded.olist_updated_at)`,
		r.Table(), financialListContact.Column, typed.columns, typed.values, changed, changed, referenceAssignment("c", financialListContact.Column, "list_item", financialListContact.path), typed.assignments)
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
		contact, err := StoreReference(ctx, tx, account, financialListContact.Target.Name, revision, f[financialListContact.path], false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement,
			account, id, body, revision, updated, contact); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r FinancialAccount) StoreDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := financialFields(body, r.detailFields)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid financial account detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, f[r.detailContact], false)
	if err != nil {
		return err
	}
	category, err := StoreReference(ctx, tx, account, revenueExpenseCategories.Name, revision, f["categoria"], false)
	if err != nil {
		return err
	}
	method, err := StoreReference(ctx, tx, account, r.methodResource, revision, f[r.methodField], false)
	if err != nil {
		return err
	}
	typed := r.typedProjection(true, "c", "detail")
	statement := fmt.Sprintf(`INSERT INTO %s AS c
 (account_id,olist_id,detail,raw,revision,contact_id,revenue_expense_category_id,%s,detail_checked_at%s)
 SELECT $1,$2,$3,$3,$4,$5,$6,$7,statement_timestamp()%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 detail_checked_at=excluded.detail_checked_at,detail_pending=false,%s,%s,%s%s
 WHERE replica.observation_is_current(c.revision,excluded.revision,c.olist_updated_at,excluded.olist_updated_at)`,
		r.Table(), r.methodColumn, typed.columns, typed.values, referenceAssignment("c", "contact_id", "detail", r.detailContact),
		referenceAssignment("c", "revenue_expense_category_id", "detail", "categoria"), referenceAssignment("c", r.methodColumn, "detail", r.methodField), typed.assignments)
	_, err = tx.Exec(ctx, statement, account, id, body, revision, contact, category, method)
	return err
}

func (r FinancialAccount) StoreMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return r.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)", markerKeys)
}
