package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListServiceOrders      = "ListarOrdemServicoAction"
	GetServiceOrder        = "ObterOrdemServicoAction"
	GetServiceOrderMarkers = "ObterMarcadoresOrdemServicoAction"

	serviceOrderListStatusScope   = schemaProperties + "ListagemOrdemServicoResponseModel/properties/situacao"
	serviceOrderDetailStatusScope = schemaProperties + "ObterOrdemServicoModelResponse/properties/situacao"
)

var ServiceOrders = Resource{Name: "service_orders", Label: "Service orders", Cadence: cadenceDocuments}

var serviceOrderTypedFields = []typedField{
	serviceOrderStatusCodes.integerField(typedField{column: "status", detailPath: "situacao", enum: serviceOrderDetailStatusScope, listEnum: serviceOrderListStatusScope}),
	{column: "date", cast: "date", detailPath: "data"},
	// Olist sends this local date-time without an offset.
	{column: "expected_at", detailPath: "dataPrevista", transform: invoiceTimestamp},
	{column: "listed_amount", cast: "numeric", listPath: "valor", listOnly: true, money: true},
	{column: "service_order_number", detailPath: "numeroOrdemServico"},
	{column: "service_amount", cast: "numeric", detailPath: "totalServicos", detailOnly: true, money: true},
	{column: "total_amount", cast: "numeric", detailPath: "totalOrdemServico", detailOnly: true, money: true},
	{column: "parts_amount", cast: "numeric", detailPath: "totalPecas", detailOnly: true, money: true},
	{column: "equipment", detailPath: "equipamento", detailOnly: true},
	{column: "equipment_serial_number", detailPath: "equipamentoSerie", detailOnly: true},
	{column: "problem_description", detailPath: "descricaoProblema", detailOnly: true},
	{column: "notes", detailPath: "observacoes", detailOnly: true},
	{column: "quote", cast: "boolean", detailPath: "orcar", detailOnly: true},
	{column: "quoted", cast: "boolean", detailPath: "orcado", detailOnly: true},
	{column: "service_notes", detailPath: "observacoesServico", detailOnly: true},
	{column: "internal_notes", detailPath: "observacoesInternas", detailOnly: true},
	{column: "commission_rate", cast: "numeric", detailPath: "alqComissao", detailOnly: true},
	{column: "commission_amount", cast: "numeric", detailPath: "vlrComissao", detailOnly: true, money: true},
	{column: "discount_amount", cast: "numeric", detailPath: "desconto", detailOnly: true, money: true},
	{column: "service_location_id", detailPath: "idLocalPrestacao", detailOnly: true},
	{column: "completion_date", cast: "date", detailPath: "dataConclusao", detailOnly: true},
	{column: "technician", detailPath: "tecnico", detailOnly: true},
}

var serviceOrderListContact = payloadRelation{ResourceRelation{"contact_id", Contacts}, "cliente", true}
var serviceOrderSeller = payloadRelation{ResourceRelation{"seller_contact_id", Contacts}, "vendedor", false}

func parityGroupL() []ResourceSpec {
	return []ResourceSpec{{
		Resource: ServiceOrders, typedFields: serviceOrderTypedFields,
		ListOperation: ListServiceOrders, listReferencePaths: payloadListReferencePaths(serviceOrderListContact), PartitionFilter: "situacao", DecodePage: DecodeServiceOrderPage, StorePage: storeServiceOrderPage,
		MarkerOperation: GetServiceOrderMarkers, StoreMarkers: StoreServiceOrderMarkers,
		Detail: DetailPolicy{
			Operation: GetServiceOrder, PendingPredicate: detailPending,
			PendingDate: recordDate, Dependencies: serviceOrderDependencies,
			Store:                storeServiceOrderDetail,
			RefreshClearsMarkers: true,
		},
		Relations: []ResourceRelation{
			serviceOrderListContact.ResourceRelation, serviceOrderSeller.ResourceRelation,
			{"revenue_expense_category_id", revenueExpenseCategories}, {"payment_form_id", PaymentForms},
			{"price_list_id", priceLists}, {"deposit_id", deposits},
		},
	}}
}

// serviceOrderFields reads one service-order record. It checks the identity, not
// the key set: Olist adds fields that the contract does not document (live:
// formaPagamento), and the stored JSON keeps them (0109 rule 1).
func serviceOrderFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid service order identity"))
}

// DecodeServiceOrderPage accepts the documented single record and the paged
// live shape. The contract gap is recorded in docs/olist-api.md. The answer
// decides which shape it is: a body that holds itens must be a valid page, so a
// partial page can never be read as one record.
func DecodeServiceOrderPage(body []byte, limit, offset int64) (ListPage, error) {
	var shape map[string]json.RawMessage
	// A body with itens or paginacao is a page, and it must be a valid one: a
	// partial page never reads as one record.
	if json.Unmarshal(body, &shape) == nil && (shape["itens"] != nil || shape["paginacao"] != nil) {
		return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
			_, id, err := serviceOrderFields(item)
			return id, err
		})
	}
	if offset != 0 || limit < 1 {
		return ListPage{}, telemetry.NewCause("invalid service order list")
	}
	if _, _, recordErr := serviceOrderFields(body); recordErr != nil {
		return ListPage{}, recordErr
	}
	var page ListPage
	page.Items = []json.RawMessage{body}
	page.Page.Limit, page.Page.Offset, page.Page.Total = limit, 0, 1
	return page, nil
}

func serviceOrderReferences(item fields, detail bool) ([]reference, error) {
	if !detail {
		ref, err := referenceOf(serviceOrderListContact.Column, serviceOrderListContact.Target.Name, item[serviceOrderListContact.path])
		if err != nil {
			return nil, err
		}
		return []reference{ref}, nil
	}
	// Olist writes 0 for a price list or deposit that is not set (live, 0097).
	// The key stays present, so the store clears the old foreign key.
	priceList, err := olistReference(item["idListaPreco"])
	if err != nil {
		return nil, err
	}
	deposit, err := olistReference(item["idDeposito"])
	if err != nil {
		return nil, err
	}
	// Some details name the form with only its ID or the payment-form object.
	form := item["formaRecebimento"]
	if form == nil {
		form = item["formaPagamento"]
	}
	if form == nil {
		form = item["idForma"]
	}
	refs := make([]reference, 0, 6)
	for _, pair := range []struct {
		column, resource string
		raw              json.RawMessage
	}{
		{"contact_id", Contacts.Name, item["contato"]},
		{serviceOrderSeller.Column, serviceOrderSeller.Target.Name, item[serviceOrderSeller.path]},
		{"revenue_expense_category_id", revenueExpenseCategories.Name, item["categoria"]},
		{"payment_form_id", PaymentForms.Name, form},
	} {
		ref, err := referenceOf(pair.column, pair.resource, pair.raw)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return append(refs,
		reference{column: "price_list_id", resource: priceLists.Name, value: priceList},
		reference{column: "deposit_id", resource: deposits.Name, value: deposit},
	), nil
}

func serviceOrderDependencies(body []byte) ([]Dependency, error) {
	item, _, err := serviceOrderFields(body)
	if err != nil {
		return nil, err
	}
	refs, err := serviceOrderReferences(item, true)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	for _, ref := range refs {
		dep := Dependency{Resource: ref.resource, ID: ref.value.ID()}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	return deps, nil
}

func storeServiceOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := ServiceOrders.typedProjection(false, "s", "list_item")
	statement := `INSERT INTO ` + ServiceOrders.Table() + ` AS s
 (account_id,olist_id,list_item,list_revision,revision,detail_pending,` + serviceOrderListContact.Column + `,markers_present,markers_revision` + typed.columns + `)
 SELECT $1,$2,$3,$4::bigint,$4::bigint,true,$5,$6,CASE WHEN $6 THEN $4::bigint END` + typed.values + `
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  reference_item=CASE WHEN s.detail IS NULL OR s.deleted_at IS NOT NULL THEN NULL ELSE s.reference_item END,
  revision=GREATEST(s.revision,excluded.revision),
  detail_pending=s.detail_pending OR (s.revision < excluded.revision AND (s.deleted_at IS NOT NULL OR s.list_item IS DISTINCT FROM excluded.list_item)),
  markers_present=CASE WHEN s.markers_revision > excluded.list_revision THEN s.markers_present
   WHEN excluded.markers_present THEN true
   WHEN s.list_item IS DISTINCT FROM excluded.list_item THEN false ELSE s.markers_present END,
  markers_revision=GREATEST(s.markers_revision,excluded.markers_revision),
  ` + referenceAssignment("s", serviceOrderListContact.Column, "list_item", serviceOrderListContact.path) + `,
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + typed.assignments + `
 WHERE (s.deleted_at IS NULL OR s.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(s.list_revision,0),excluded.list_revision,NULL,NULL)
 RETURNING s.revision, s.markers_revision IS NOT DISTINCT FROM $4`
	for i, body := range page.Items {
		item, id, err := serviceOrderFields(body)
		if err != nil {
			return err
		}
		contactRef, err := olistReference(item[serviceOrderListContact.path])
		if err != nil {
			return err
		}
		contact, err := StoreReference(ctx, tx, account, serviceOrderListContact.Target.Name, revision, contactRef, false)
		if err != nil {
			return err
		}
		markers := item["marcadores"]
		_, observed, err := ownedRows(markers, false)
		if err != nil {
			return err
		}
		var parentRevision int64
		var markersApplied bool
		err = tx.QueryRow(ctx, statement, account, id, body, revision, contact, observed).Scan(&parentRevision, &markersApplied)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if observed && markersApplied {
			if err := ServiceOrders.storeMarkerRows(ctx, tx, account, id, parentRevision, revision, markers, authoritativeObservation); err != nil {
				return err
			}
		}
		if scan != 0 {
			if err := ServiceOrders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func storeServiceOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := serviceOrderFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid service order detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	refs, err := serviceOrderReferences(item, true)
	if err != nil {
		return err
	}
	keys, err := storeReferences(ctx, tx, account, refs, revision)
	if err != nil {
		return err
	}
	typed := ServiceOrders.typedProjection(true, "s", "detail")
	columns := make([]string, 0, len(refs))
	values := make([]string, 0, len(refs))
	assignments := make([]string, 0, len(refs))
	args := []any{account, id, body, revision}
	for _, ref := range refs {
		columns = append(columns, ref.column)
		args = append(args, keys[ref.column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		if ref.value.Present() {
			assignments = append(assignments, ","+ref.column+"=excluded."+ref.column)
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO `+ServiceOrders.Table()+` AS s
 (account_id,olist_id,detail,revision,`+strings.Join(columns, ",")+`,detail_checked_at`+typed.columns+`)
 SELECT $1,$2,$3,$4,`+strings.Join(values, ",")+`,statement_timestamp()`+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,reference_item=NULL,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at,
  olist_updated_at=COALESCE(excluded.olist_updated_at,s.olist_updated_at)`+strings.Join(assignments, "")+typed.assignments+`
 WHERE replica.observation_is_current(s.revision,excluded.revision,s.olist_updated_at,excluded.olist_updated_at)`, args...)
	return err
}

func StoreServiceOrderMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return ServiceOrders.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)")
}
