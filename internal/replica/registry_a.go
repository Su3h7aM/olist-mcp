package replica

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group A holds the catalogue lookups of docs/replica-parity.md
// section 4. They sit in tier 0 and 1: none of them references another
// replicated resource, except a freight method that belongs to a shipping
// method. Their resource name is the reviewed table name.
const (
	ListContactTypes     = "ListarTiposDeContatosAction"
	ListPaymentTypes     = "ListarFormasPagamentoAction"
	GetPaymentType       = "ObterFormaPagamentoAction"
	ListReceivingMethods = "ListarFormasRecebimentoAction"
	GetReceivingMethod   = "ObterFormaRecebimentoAction"
	ListPaymentMethods   = "ListarMeiosRecebimentoAction"
	ListShippingMethods  = "ListarFormasEnvioAction"
	GetShippingMethod    = "ObterFormaEnvioAction"
)

var (
	contactTypes     = Resource{Name: "contact_types", Label: "Contact types", Interval: 15 * time.Minute}
	paymentTypes     = Resource{Name: "payment_types", Label: "Payment types", Interval: 15 * time.Minute}
	receivingMethods = Resource{Name: "receiving_methods", Label: "Receiving methods", Interval: 15 * time.Minute}
	paymentMethods   = Resource{Name: "payment_methods", Label: "Payment methods", Interval: 15 * time.Minute}
	shippingMethods  = Resource{Name: "shipping_methods", Label: "Shipping methods", Interval: 15 * time.Minute}

	carriers         = Resource{Name: "carriers"}
	freightMethods   = Resource{Name: "freight_methods"}
	transactionTypes = Resource{Name: "transaction_types"}
	ecommerce        = Resource{Name: "ecommerce_channels"}
)

// catalogueLookups returns the registry entries of parity group A. The five
// lists page like the other reference lists, except /meios-recebimento: the
// contract documents no pagination for it. Carriers, freight methods,
// transaction types and ecommerce channels have no route of their own, so a
// parent response fills them.
func catalogueLookups() []ResourceSpec {
	return []ResourceSpec{
		{Resource: contactTypes, Reference: true, ListOperation: ListContactTypes,
			DecodePage: decodeReferencePage, StorePage: contactTypes.storeStandaloneReferencePage,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "contact_profile", detailPath: "perfilContato", enum: schemaProperties + "ListarTiposDeContatosModelResponse/properties/perfilContato"},
			}},
		{Resource: paymentTypes, Reference: true, ListOperation: ListPaymentTypes,
			DecodePage: decodeReferencePage, StorePage: paymentTypes.storeStandaloneReferencePage,
			Detail: DetailPolicy{Operation: GetPaymentType},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "FormaPagamentoModel/properties/situacao"},
			}},
		{Resource: receivingMethods, Reference: true, ListOperation: ListReceivingMethods,
			DecodePage: decodeReferencePage, StorePage: receivingMethods.storeStandaloneReferencePage,
			Detail: DetailPolicy{Operation: GetReceivingMethod},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "FormaRecebimentoModel/properties/situacao"},
			}},
		{Resource: paymentMethods, Reference: true, ListOperation: ListPaymentMethods, Unpaginated: true,
			DecodePage: decodeReferenceItems, StorePage: paymentMethods.storeStandaloneReferencePage,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "type", detailPath: "tipo", enum: schemaProperties + "MeioRecebimentoResponseModel/properties/tipo"},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "MeioRecebimentoResponseModel/properties/situacao"},
				{column: "bank_code", detailPath: "detalhes,banco", enum: schemaProperties + "MeioRecebimentoBancoDetalheResponseModel/properties/banco"},
				{column: "gateway_code", cast: "bigint", detailPath: "detalhes,gateway", enum: schemaProperties + "MeioRecebimentoGatewayDetalheResponseModel/properties/gateway"},
				{column: "details_description", detailPath: "detalhes,descricao"},
			}},
		{Resource: shippingMethods, Reference: true, ListOperation: ListShippingMethods,
			DecodePage: decodeReferencePage, StorePage: shippingMethods.storeStandaloneReferencePage,
			onReferenceDetail: storeFreightMethods,
			Detail: DetailPolicy{Operation: GetShippingMethod, PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false",
				Store: shippingMethods.StoreReferenceDetail, Refresh: standardDetailRefresh},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "type", detailPath: "tipo", enum: schemaProperties + "FormaEnvioModel/properties/tipo"},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "FormaEnvioModel/properties/situacao"},
				{column: "logistics_gateway_id", cast: "bigint", detailPath: "gatewayLogistico,id"},
				{column: "logistics_gateway", detailPath: "gatewayLogistico,nome"},
			}},
		{Resource: freightMethods, Reference: true, Relations: []ResourceRelation{{"shipping_method_id", shippingMethods}},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "code", detailPath: "codigo"},
				{column: "external_code", detailPath: "codigoExterno"},
				{column: "delivery_type", detailPath: "tipoEntrega", enum: schemaProperties + "FormaFreteModel/properties/tipoEntrega"},
			}},
		{Resource: carriers, Reference: true,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "freight_payer", detailPath: "fretePorConta", enum: schemaProperties + "TransportadorResponseModel/properties/fretePorConta"},
			}},
		{Resource: transactionTypes, Reference: true,
			typedFields: []typedField{{column: "name", detailPath: "nome"}}},
		{Resource: ecommerce, Reference: true,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "sales_channel", detailPath: "canalVenda"},
			}},
	}
}

// decodeReferenceItems reads the unpaginated `itens` response of
// /meios-recebimento. The contract documents no `paginacao` for it, and the
// decoder ignores one if the live response carries it.
func decodeReferenceItems(body []byte, _, offset int64) (ListPage, error) {
	var page ListPage
	if offset != 0 {
		return page, telemetry.NewCause("invalid unpaginated list")
	}
	items, total, err := objectItems(paymentMethods.Name, body)
	if err != nil {
		return page, err
	}
	page.Items, page.Page.Total = items, total
	return page, validateListIDs(items, referenceListID)
}

// storeFreightMethods stores the freight methods that a shipping method detail
// lists. It runs as the onReferenceDetail of the shipping method, so a detail
// that lost the parent row changes no link, and a dependency load writes them
// too. The relation lives on the freight method: a shipping method lists many,
// so one key on the parent row cannot hold them. A freight method that leaves
// the list keeps its row and loses the link, because an order, an invoice or a
// quote can name it too.
func storeFreightMethods(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var f fields
	if json.Unmarshal(body, &f) != nil {
		return telemetry.NewCause("invalid shipping method detail")
	}
	listed, err := f.collection("formasFrete")
	if err != nil {
		return telemetry.NewCause("invalid shipping method freight list")
	}
	if !listed.Present() {
		// The detail does not carry the freight methods, so it cannot unlink one.
		return nil
	}
	row, err := currentRow(ctx, tx, shippingMethods, account, id, revision)
	if err != nil || row == 0 {
		return err
	}
	ids := make([]int64, 0, len(listed.Rows()))
	for _, item := range listed.Rows() {
		value, err := olistReference(item)
		if err != nil || value.ID() <= 0 {
			return telemetry.NewCause("invalid freight method")
		}
		freight := value.ID()
		ids = append(ids, freight)
		if _, err := StoreReference(ctx, tx, account, freightMethods.Name, revision, value, true); err != nil {
			return err
		}
		// Only a shipping method detail loads a freight method. A newer one owns
		// the link, also when it came from another shipping method. A newer
		// embedded summary names no shipping method, so it does not fence.
		if _, err := tx.Exec(ctx, `UPDATE `+freightMethods.Table()+`
 SET shipping_method_id=$3 WHERE account_id=$1 AND olist_id=$2 AND (NOT detail_loaded OR revision<=$4)`,
			account, freight, row, revision); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE `+freightMethods.Table()+`
 SET shipping_method_id=NULL WHERE account_id=$1 AND shipping_method_id=$2 AND olist_id <> ALL($3)`, account, row, ids)
	return err
}
