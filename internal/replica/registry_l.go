package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListServiceOrders      = "ListarOrdemServicoAction"
	GetServiceOrder        = "ObterOrdemServicoAction"
	GetServiceOrderMarkers = "ObterMarcadoresOrdemServicoAction"

	serviceOrderListStatusScope   = schemaProperties + "ListagemOrdemServicoResponseModel/properties/situacao"
	serviceOrderDetailStatusScope = schemaProperties + "ObterOrdemServicoModelResponse/properties/situacao"
)

var ServiceOrders = Resource{Name: "service_orders", Label: "Service orders", Interval: 15 * time.Minute}

var serviceOrderListFields = strings.Fields("id situacao data dataPrevista valor numeroOrdemServico cliente marcadores")
var serviceOrderDetailFields = strings.Fields("id situacao data dataPrevista totalServicos totalOrdemServico totalPecas numeroOrdemServico equipamento equipamentoSerie descricaoProblema observacoes orcar orcado observacoesServico observacoesInternas alqComissao vlrComissao idForma idContaContabil desconto idListaPreco idLocalPrestacao idDeposito dataConclusao vendedor contato tecnico categoria formaRecebimento")

var serviceOrderTypedFields = []typedField{
	{column: "status", detailPath: "situacao"},
	{column: "date", cast: "date", detailPath: "data"},
	// Olist sends this local date-time without an offset.
	{column: "expected_date", detailPath: "dataPrevista", transform: invoiceTimestamp},
	{column: "amount", cast: "numeric", listPath: "valor", listOnly: true},
	{column: "service_order_number", detailPath: "numeroOrdemServico"},
	{column: "service_total", cast: "numeric", detailPath: "totalServicos", detailOnly: true},
	{column: "service_order_total", cast: "numeric", detailPath: "totalOrdemServico", detailOnly: true},
	{column: "piece_count", cast: "numeric", detailPath: "totalPecas", detailOnly: true},
	{column: "equipment", detailPath: "equipamento", detailOnly: true},
	{column: "equipment_serial_number", detailPath: "equipamentoSerie", detailOnly: true},
	{column: "problem_description", detailPath: "descricaoProblema", detailOnly: true},
	{column: "notes", detailPath: "observacoes", detailOnly: true},
	{column: "quote", cast: "boolean", detailPath: "orcar", detailOnly: true},
	{column: "quoted", cast: "boolean", detailPath: "orcado", detailOnly: true},
	{column: "service_notes", detailPath: "observacoesServico", detailOnly: true},
	{column: "internal_notes", detailPath: "observacoesInternas", detailOnly: true},
	{column: "commission_rate", cast: "numeric", detailPath: "alqComissao", detailOnly: true},
	{column: "commission_amount", cast: "numeric", detailPath: "vlrComissao", detailOnly: true},
	{column: "form_id", cast: "bigint", detailPath: "idForma", detailOnly: true},
	{column: "accounting_account_id", cast: "bigint", detailPath: "idContaContabil", detailOnly: true},
	{column: "discount", cast: "numeric", detailPath: "desconto", detailOnly: true},
	{column: "service_location_id", detailPath: "idLocalPrestacao", detailOnly: true},
	{column: "completed_at", cast: "date", detailPath: "dataConclusao", detailOnly: true},
	{column: "technician", detailPath: "tecnico", detailOnly: true},
}

func parityGroupL() []ResourceSpec {
	return []ResourceSpec{{
		Resource: ServiceOrders, typedFields: serviceOrderTypedFields,
		ListOperation: ListServiceOrders, PartitionFilter: "situacao", DecodePage: DecodeServiceOrderPage, StorePage: storeServiceOrderPage,
		MarkerOperation: GetServiceOrderMarkers, StoreMarkers: StoreServiceOrderMarkers,
		Detail: DetailPolicy{
			Operation: GetServiceOrder, PendingPredicate: detailPending,
			OrderBy: "date DESC NULLS LAST,olist_id DESC", Dependencies: serviceOrderDependencies,
			Store:   storeServiceOrderDetail,
			Refresh: DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval, InvalidateMarkers: true},
		},
		Relations: []ResourceRelation{
			{"contact_id", Contacts}, {"seller_id", sellers},
			{"revenue_expense_category_id", revenueExpenseCategories}, {"receiving_method_id", receivingMethods},
			{"price_list_id", priceLists}, {"deposit_id", deposits},
		},
	}}
}

func serviceOrderFields(body []byte, allowed []string) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid service order identity")
	}
	for name := range item {
		if !slices.Contains(allowed, name) {
			return nil, 0, telemetry.NewCause("unknown service order field")
		}
	}
	return item, item.id("id"), nil
}

// DecodeServiceOrderPage accepts the documented single record and the paged
// live shape. The contract gap is recorded in docs/olist-api.md.
func DecodeServiceOrderPage(body []byte, limit, offset int64) (ListPage, error) {
	page, err := decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := serviceOrderFields(item, serviceOrderListFields)
		return id, err
	})
	if err == nil {
		return page, nil
	}
	if offset != 0 || limit < 1 {
		return ListPage{}, telemetry.NewCause("invalid service order list")
	}
	if _, _, recordErr := serviceOrderFields(body, serviceOrderListFields); recordErr != nil {
		return ListPage{}, recordErr
	}
	page.Items = []json.RawMessage{body}
	page.Page.Limit, page.Page.Offset, page.Page.Total = limit, 0, 1
	return page, nil
}

func serviceOrderIDBody(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if string(raw) == "null" {
		return json.RawMessage("null"), nil
	}
	var id int64
	if json.Unmarshal(raw, &id) != nil || id <= 0 {
		return nil, telemetry.NewCause("invalid service order reference")
	}
	return json.Marshal(fields{"id": raw})
}

func serviceOrderReferences(item fields, detail bool) ([]reference, error) {
	if !detail {
		return []reference{{"contact_id", Contacts.Name, item["cliente"]}}, nil
	}
	priceList, err := serviceOrderIDBody(item["idListaPreco"])
	if err != nil {
		return nil, err
	}
	deposit, err := serviceOrderIDBody(item["idDeposito"])
	if err != nil {
		return nil, err
	}
	return []reference{
		{"contact_id", Contacts.Name, item["contato"]},
		{"seller_id", sellers.Name, item["vendedor"]},
		{"revenue_expense_category_id", revenueExpenseCategories.Name, item["categoria"]},
		{"receiving_method_id", receivingMethods.Name, item["formaRecebimento"]},
		{"price_list_id", priceLists.Name, priceList},
		{"deposit_id", deposits.Name, deposit},
	}, nil
}

func serviceOrderDependencies(body []byte) ([]Dependency, error) {
	item, _, err := serviceOrderFields(body, serviceOrderDetailFields)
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
		dep := Dependency{Resource: ref.resource, ID: ReferenceID(ref.body)}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	return deps, nil
}

func storeServiceOrderStatus(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, scope, guard string) error {
	var item fields
	if json.Unmarshal(body, &item) != nil {
		return telemetry.NewCause("invalid service order")
	}
	raw, present := item["situacao"]
	if !present {
		return nil
	}
	status, err := observationEnum(raw, scope)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE `+ServiceOrders.Table()+` SET status=$3
 WHERE account_id=$1 AND olist_id=$2 AND `+guard, account, id, status, revision)
	return err
}

func storeServiceOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := ServiceOrders.typedProjection(false, "s", "list_item")
	statement := `INSERT INTO ` + ServiceOrders.Table() + ` AS s
 (account_id,olist_id,list_item,raw,list_revision,revision,detail_pending,contact_id,markers,markers_revision` + typed.columns + `)
 SELECT $1,$2,$3,$3,$4::bigint,$4::bigint,true,$5,$6,CASE WHEN $6::jsonb IS NULL THEN NULL ELSE $4::bigint END` + typed.values + `
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  raw=CASE WHEN s.detail IS NULL OR s.deleted_at IS NOT NULL THEN excluded.raw ELSE s.raw END,
  revision=GREATEST(s.revision,excluded.revision),
  detail_pending=s.detail_pending OR (s.revision < excluded.revision AND (s.deleted_at IS NOT NULL OR s.list_item IS DISTINCT FROM excluded.list_item)),
  markers=CASE WHEN s.markers_revision > excluded.list_revision THEN s.markers
   WHEN excluded.markers IS NOT NULL THEN excluded.markers
   WHEN s.list_item IS DISTINCT FROM excluded.list_item THEN NULL ELSE s.markers END,
  markers_revision=GREATEST(s.markers_revision,CASE WHEN excluded.markers IS NOT NULL THEN excluded.list_revision END),
  ` + referenceAssignment("s", "contact_id", "list_item", "cliente") + `,
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + typed.assignments + `
 WHERE (s.deleted_at IS NULL OR s.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(s.list_revision,0),excluded.list_revision,NULL,NULL)`
	for i, body := range page.Items {
		item, id, err := serviceOrderFields(body, serviceOrderListFields)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := ServiceOrders.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, item["cliente"], false)
		if err != nil {
			return err
		}
		var markers json.RawMessage
		if raw := item["marcadores"]; len(raw) != 0 && string(raw) != "null" {
			if !json.Valid(raw) {
				return telemetry.NewCause("invalid service order markers")
			}
			markers = raw
		}
		if _, err := tx.Exec(ctx, statement, account, id, body, revision, contact, markers); err != nil {
			return err
		}
		if err := storeServiceOrderStatus(ctx, tx, account, id, revision, body, serviceOrderListStatusScope, "list_revision=$4::bigint AND revision<=$4::bigint"); err != nil {
			return err
		}
		if scan != 0 {
			if err := ServiceOrders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func storeServiceOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := serviceOrderFields(body, serviceOrderDetailFields)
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
		if ref.body != nil {
			assignments = append(assignments, ","+ref.column+"=excluded."+ref.column)
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO `+ServiceOrders.Table()+` AS s
 (account_id,olist_id,detail,raw,revision,`+strings.Join(columns, ",")+`,detail_checked_at`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,`+strings.Join(values, ",")+`,statement_timestamp()`+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at,
  olist_updated_at=COALESCE(excluded.olist_updated_at,s.olist_updated_at)`+strings.Join(assignments, "")+typed.assignments+`
 WHERE replica.observation_is_current(s.revision,excluded.revision,s.olist_updated_at,excluded.olist_updated_at)`, args...)
	if err != nil {
		return err
	}
	return storeServiceOrderStatus(ctx, tx, account, id, revision, body, serviceOrderDetailStatusScope, "revision=$4::bigint")
}

func StoreServiceOrderMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return ServiceOrders.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)", markerKeys)
}
