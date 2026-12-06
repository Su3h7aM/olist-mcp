package replica

import (
	"context"
	"encoding/json"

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
	{column: "listed_amount", cast: "numeric", listPath: "valor", listOnly: true},
	{column: "service_order_number", detailPath: "numeroOrdemServico"},
	{column: "service_amount", cast: "numeric", detailPath: "totalServicos", detailOnly: true},
	{column: "total_amount", cast: "numeric", detailPath: "totalOrdemServico", detailOnly: true},
	{column: "parts_amount", cast: "numeric", detailPath: "totalPecas", detailOnly: true},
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
	{column: "discount_amount", cast: "numeric", detailPath: "desconto", detailOnly: true},
	{column: "service_location_id", detailPath: "idLocalPrestacao", detailOnly: true},
	{column: "completion_date", cast: "date", detailPath: "dataConclusao", detailOnly: true},
	{column: "technician", detailPath: "tecnico", detailOnly: true},
}

var serviceOrderFields = identifier(telemetry.NewCause("invalid service order identity"))

var serviceOrderDoc = (&document{Resource: ServiceOrders, identify: identifier(telemetry.NewCause("invalid service order identity")),
	badDetail: telemetry.NewCause("invalid service order detail"), markers: true,
	refs: []docRef{
		{column: "contact_id", target: Contacts, list: "cliente", detail: "contato"},
		{column: "seller_contact_id", target: Contacts, detail: "vendedor"},
		{column: "revenue_expense_category_id", target: revenueExpenseCategories, detail: "categoria"},
		// Some details name the form with only its ID or the payment-form object.
		{column: "payment_form_id", target: PaymentForms, detail: "formaRecebimento|formaPagamento|idForma"},
		// Olist writes 0 for a price list or deposit that is not set (live, 0097): the
		// key stays present, so the store clears the old foreign key.
		{column: "price_list_id", target: priceLists, detail: "idListaPreco"},
		{column: "deposit_id", target: deposits, detail: "idDeposito"},
	}}).init()

func serviceOrderSpecs() []ResourceSpec {
	return []ResourceSpec{{
		Resource: ServiceOrders, typedFields: serviceOrderTypedFields,
		ListOperation: ListServiceOrders, listReferencePaths: serviceOrderDoc.listPaths(), PartitionFilter: "situacao",
		DecodePage: DecodeServiceOrderPage, StorePage: serviceOrderDoc.storeList,
		MarkerOperation: GetServiceOrderMarkers, StoreMarkers: StoreServiceOrderMarkers,
		Detail: DetailPolicy{
			Operation: GetServiceOrder, PendingPredicate: detailPending,
			PendingDate: recordDate, Dependencies: serviceOrderDoc.dependencies,
			Store:                serviceOrderDoc.storeDetail,
			RefreshClearsMarkers: true,
		},
		Relations: serviceOrderDoc.relations(),
	}}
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

func StoreServiceOrderMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return ServiceOrders.storeMarkers(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)")
}
