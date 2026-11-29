package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func buildReadModel() (readModel, error) {
	var nameError error
	name := func(kind vocabulary.Kind, scope, upstream string) string {
		english, ok := vocabulary.English(kind, scope, upstream)
		if !ok && nameError == nil {
			nameError = fmt.Errorf("missing query vocabulary: %s", vocabulary.Key{Kind: kind, Scope: scope, Olist: upstream})
		}
		return english
	}
	const schemaPrefix = "#/components/schemas/"
	field := func(schema, upstream string, kind fieldType, observed observation) fieldDescriptor {
		label := name(vocabulary.Field, schemaPrefix+schema, upstream)
		return fieldDescriptor{name: label, column: label, kind: kind, observed: observed}
	}
	storedAs := func(f fieldDescriptor, column string) fieldDescriptor {
		f.column = column
		return f
	}
	identity := func(schema string) fieldDescriptor {
		f := field(schema, "id", integer, eitherObservation)
		f.column, f.rangeKey, f.indexKey = "olist_id", "olist_id", "olist_id"
		return f
	}
	enums := make(map[string][]enumValue)
	for _, item := range vocabulary.Inventory() {
		if item.Kind == vocabulary.Enum {
			if slug, ok := vocabulary.English(item.Kind, item.Scope, item.Olist); ok {
				enums[item.Scope] = append(enums[item.Scope], enumValue{code: item.Olist, slug: slug})
			}
		}
	}
	enum := func(f fieldDescriptor, schema, upstream string) fieldDescriptor {
		f.enumScope = schemaPrefix + schema + "/properties/" + upstream
		f.enumValues = enums[f.enumScope]
		return f
	}
	measure := func(f fieldDescriptor, unit string) fieldDescriptor {
		f.unit, f.rangeKey = unit, f.column
		return f
	}

	const (
		orderList   = "ListagemPedidoModelResponse"
		orderDetail = "ObterPedidoModelResponse"
		contact     = "ContatoModel"
		contactID   = "ObterContatoModelResponse"
		product     = "ObterProdutoModelResponse"
		item        = "ItemPedidoResponseModel"
		brl         = "BRL"
	)
	orders, err := rootDescriptor(replica.ListOrders, replica.GetOrder, []fieldDescriptor{
		identity(orderList),
		measure(field(orderList, "numeroPedido", integer, listObservation), ""),
		enum(field(orderList, "situacao", integer, listObservation), orderDetail, "situacao"),
		field(orderList, "dataCriacao", text, listObservation),
		measure(storedAs(field(orderList, "valor", decimal, listObservation), "total_value"), brl),
	})
	if err != nil {
		return readModel{}, err
	}
	contacts, err := rootDescriptor(replica.ListContacts, replica.GetContact, []fieldDescriptor{
		identity(contactID),
		field(contact, "nome", text, eitherObservation),
		field(contact, "codigo", text, eitherObservation),
		field(contact, "cpfCnpj", text, detailObservation),
		enum(field(contact, "situacao", text, detailObservation), contact, "situacao"),
		enum(field(contact, "tipoPessoa", text, detailObservation), contact, "tipoPessoa"),
		field(contact, "email", text, detailObservation),
		field(contact, "telefone", text, detailObservation),
	})
	if err != nil {
		return readModel{}, err
	}
	products, err := rootDescriptor(replica.ListProducts, replica.GetProduct, []fieldDescriptor{
		identity(product),
		storedAs(field(product, "descricao", text, eitherObservation), "name"),
		field(product, "sku", text, eitherObservation),
		enum(field(product, "situacao", text, detailObservation), product, "situacao"),
		enum(field(product, "tipo", text, detailObservation), product, "tipo"),
		measure(field("PrecoProdutoResponseModel", "preco", decimal, detailObservation), brl),
		field(product, "marca", text, detailObservation),
	})
	if err != nil {
		return readModel{}, err
	}
	items := entityDescriptor{
		name: name(vocabulary.Resource, "", "pedidos/itens"), module: orders.module,
		orderKey: "ordinal",
		fields: []fieldDescriptor{
			measure(field(item, "quantidade", decimal, detailObservation), ""),
			measure(field(item, "valorUnitario", decimal, detailObservation), brl),
		},
	}
	for i := range items.fields {
		items.fields[i].module = items.module
	}
	const (
		orderEntity = iota
		contactEntity
		productEntity
		itemEntity
	)
	customer := name(vocabulary.Relation, "pedidos", "cliente")
	productRelation := name(vocabulary.Relation, "pedidos/itens", "produto")
	orderID := name(vocabulary.PathParameter, "/pedidos/{idPedido}", orders.demand.pathParameter)
	model := readModel{
		entities: []entityDescriptor{orders, contacts, products, items},
		relations: []relationDescriptor{
			{name: customer, module: contacts.module,
				from: orderEntity, to: contactEntity, foreignKey: customer + "_id", observed: detailObservation},
			{name: name(vocabulary.Relation, "pedidos", "itens"), module: items.module,
				from: orderEntity, to: itemEntity, foreignKey: orderID, collection: true, observed: detailObservation},
			{name: productRelation, module: products.module,
				from: itemEntity, to: productEntity, foreignKey: productRelation + "_id", observed: detailObservation},
		},
	}
	if nameError != nil {
		return readModel{}, nameError
	}
	if err := model.addRegistryRoots(orderEntity); err != nil {
		return readModel{}, err
	}
	return model, model.validate()
}

const documentURL = "document_url"

func (m *readModel) addRegistryRoots(orderEntity int) error {
	for _, resource := range replica.Registry() {
		operation, _ := catalog.ByID(resource.ListOperation)
		if resource.Parent.Name != "" || !operation.List && resource.Name != "invoices" {
			continue
		}
		if slices.ContainsFunc(m.entities, func(e entityDescriptor) bool {
			return e.listOperation != "" && e.listOperation == resource.ListOperation
		}) {
			continue
		}
		fields := []fieldDescriptor{{name: "id", column: "olist_id", kind: integer, observed: eitherObservation, rangeKey: "olist_id", indexKey: "olist_id"}}
		detail := resource.Detail.Operation
		if resource.Detail.Store == nil && resource.Name != "invoices" {
			detail = ""
		}
		if resource.Name == "invoices" {
			operation, ok := catalog.ByID(catalog.InvoiceDocument)
			if !ok || len(operation.PathParams) != 1 {
				return fmt.Errorf("missing invoice document operation")
			}
			path := "/v1" + strings.Replace(operation.Path, "{"+operation.PathParams[0].Name+"}", "{id}", 1)
			fields = append(fields, fieldDescriptor{name: documentURL, column: "olist_id", kind: text, observed: eitherObservation, documentPath: path})
		}
		entity, err := rootDescriptor(resource.ListOperation, detail, fields)
		if err != nil {
			return err
		}
		if resource.Name == "invoices" {
			edge, found := invoiceRelation()
			if !found {
				return fmt.Errorf("missing order invoice relation")
			}
			m.relations = append(m.relations, relationDescriptor{name: "invoice", module: entity.module, from: orderEntity,
				to: len(m.entities), foreignKey: edge.Column, observed: detailObservation})
		}
		m.entities = append(m.entities, entity)
	}
	return nil
}

func invoiceRelation() (replica.ResourceRelation, bool) {
	orders, _ := replica.ResourceByName(replica.OrdersName)
	for _, relation := range orders.Relations {
		if relation.Target.Name == "invoices" {
			return relation, true
		}
	}
	return replica.ResourceRelation{}, false
}
