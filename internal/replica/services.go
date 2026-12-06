package replica

import (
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

var serviceOrderFields = identifier(telemetry.NewCause("invalid service order identity"))

func serviceOrderTables() []*Table {
	status := serviceOrderStatusCodes.integer("status", "situacao", serviceOrderDetailStatusScope)
	status.listEnum = serviceOrderListStatusScope
	t := &Table{
		Resource: ServiceOrders,
		typedFields: columns(
			one(status),
			dates("date:data"),
			// Olist sends this local date-time without an offset.
			timestamps("expected_at:dataPrevista"),
			[]typedField{{column: "listed_amount", cast: "numeric", listPath: "valor", listOnly: true}},
			text("service_order_number:numeroOrdemServico"),
			detailOnly(
				numeric("service_amount:totalServicos total_amount:totalOrdemServico parts_amount:totalPecas"),
				text("equipment:equipamento equipment_serial_number:equipamentoSerie problem_description:descricaoProblema notes:observacoes"),
				booleans("quote:orcar quoted:orcado"),
				text("service_notes:observacoesServico internal_notes:observacoesInternas"),
				numeric("commission_rate:alqComissao commission_amount:vlrComissao discount_amount:desconto"),
				text("service_location_id:idLocalPrestacao"),
				dates("completion_date:dataConclusao"),
				text("technician:tecnico"),
			),
		),
		Relations: []ResourceRelation{
			ref("contact_id", Contacts, "cliente").at("contato"),
			detailRef("seller_contact_id", Contacts, "vendedor"),
			detailRef("revenue_expense_category_id", revenueExpenseCategories, "categoria"),
			// Some details name the form with only its ID or the payment-form object.
			detailRef("payment_form_id", PaymentForms, "formaRecebimento|formaPagamento|idForma"),
			// Olist writes 0 for a price list or deposit that is not set (live, 0097): the
			// key stays present, so the store clears the old foreign key.
			detailRef("price_list_id", priceLists, "idListaPreco"),
			detailRef("deposit_id", deposits, "idDeposito"),
		},
		ListOperation: ListServiceOrders, PartitionFilter: "situacao", DecodePage: DecodeServiceOrderPage,
		MarkerOperation: GetServiceOrderMarkers, StoreMarkers: ServiceOrders.markerRoute(markersAfterList),
		doc: &document{identify: serviceOrderFields, badDetail: telemetry.NewCause("invalid service order detail"), markers: true},
	}
	t.Detail = DetailPolicy{Operation: GetServiceOrder, PendingPredicate: detailPending, PendingDate: recordDate,
		Dependencies: t.doc.dependencies, RefreshClearsMarkers: true}
	return []*Table{t}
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
		return pageDecoder(serviceOrderFields)(body, limit, offset)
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
