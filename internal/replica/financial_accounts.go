package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
	ListOperation, DetailOperation, MarkerOperation string
	detailContact, formField, formColumn            string
	// Only receivables link to an account-specific payment form.
	formResource string
}

var ReceivableAccount = FinancialAccount{
	Resource: Receivables, ListOperation: ListReceivables, DetailOperation: GetReceivable, MarkerOperation: GetReceivableMarkers,
	detailContact: "cliente", formField: "formaRecebimento", formResource: PaymentForms.Name, formColumn: "payment_form_id",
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

// financialFields reads one bill record. It checks the identity, not the key
// set: the stored JSON keeps a key that the contract does not list (0109 rule 1).
func financialFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid financial account identity"))
}

func (r FinancialAccount) DecodePage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := financialFields(item)
		return id, err
	})
}

func (r FinancialAccount) Dependencies(body []byte) ([]Dependency, error) {
	f, _, err := financialFields(body)
	if err != nil {
		return nil, err
	}
	deps := make([]Dependency, 0, 2)
	for _, pair := range []struct{ resource, field string }{{Contacts.Name, r.detailContact}, {r.formResource, r.formField}} {
		if id := ReferenceID(f[pair.field]); pair.resource != "" && id > 0 {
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
 (account_id,olist_id,list_item,list_revision,revision,olist_updated_at,detail_pending,%s%s)
 SELECT $1,$2,$3,$4,$4,$5,true,$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 list_item=excluded.list_item,list_revision=excluded.list_revision,
 reference_item=CASE WHEN c.detail IS NULL THEN NULL ELSE c.reference_item END,
 revision=GREATEST(c.revision,excluded.revision),olist_updated_at=COALESCE(excluded.olist_updated_at,c.olist_updated_at),
 detail_pending=c.detail_pending OR (c.revision < excluded.revision AND %s),
 markers_present=CASE WHEN %s AND c.markers_revision < excluded.list_revision THEN false ELSE c.markers_present END,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,%s%s
 WHERE (c.deleted_at IS NULL OR c.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(c.list_revision,0),excluded.list_revision,c.olist_updated_at,excluded.olist_updated_at)`,
		r.Table(), financialListContact.Column, typed.columns, typed.values, changed, changed, referenceAssignment("c", financialListContact.Column, "list_item", financialListContact.path), typed.assignments)
	for i, body := range page.Items {
		f, id, err := financialFields(body)
		if err != nil {
			return err
		}
		updated, err := receivableUpdatedAt(f)
		if err != nil {
			return err
		}
		ref, err := olistReference(f[financialListContact.path])
		if err != nil {
			return err
		}
		contact, err := StoreReference(ctx, tx, account, financialListContact.Target.Name, revision, ref, false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement,
			account, id, body, revision, updated, contact); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return r.mergeListPage(ctx, tx, account, page, revision, scan)
}

func (r FinancialAccount) StoreDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := financialFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid financial account detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	contactRef, err := olistReference(f[r.detailContact])
	if err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, contactRef, false)
	if err != nil {
		return err
	}
	categoryRef, err := olistReference(f[financeCategory.path])
	if err != nil {
		return err
	}
	category, err := StoreReference(ctx, tx, account, financeCategory.Target.Name, revision, categoryRef, false)
	if err != nil {
		return err
	}
	typed := r.typedProjection(true, "c", "detail")
	args := []any{account, id, body, revision, contact, category}
	if r.formResource != "" {
		formRef, err := olistReference(f[r.formField])
		if err != nil {
			return err
		}
		form, err := StoreReference(ctx, tx, account, r.formResource, revision, formRef, false)
		if err != nil {
			return err
		}
		typed.columns += "," + r.formColumn
		typed.values += ",$7"
		typed.assignments += "," + referenceAssignment("c", r.formColumn, "detail", r.formField)
		args = append(args, form)
	}
	statement := fmt.Sprintf(`INSERT INTO %s AS c
 (account_id,olist_id,detail,revision,contact_id,revenue_expense_category_id,detail_checked_at%s)
 SELECT $1,$2,$3,$4,$5,$6,statement_timestamp()%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 detail=excluded.detail,reference_item=NULL,revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 detail_checked_at=excluded.detail_checked_at,detail_pending=false,%s,%s%s
 WHERE replica.observation_is_current(c.revision,excluded.revision,c.olist_updated_at,excluded.olist_updated_at)`,
		r.Table(), typed.columns, typed.values, referenceAssignment("c", "contact_id", "detail", r.detailContact),
		referenceAssignment("c", financeCategory.Column, "detail", financeCategory.path), typed.assignments)
	_, err = tx.Exec(ctx, statement, args...)
	return err
}

func (r FinancialAccount) StoreMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return r.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)")
}
