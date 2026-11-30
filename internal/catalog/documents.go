package catalog

import "slices"

const InvoiceDocument = "ObterComprovanteNotaFiscalAction"

// Document describes a live download and the fields in its JSON response.
// An empty JSONFields list denotes the invoice proof with its own media types.
type Document struct {
	Kind, OperationID string
	JSONFields        []DocumentField
}

type DocumentField struct {
	Name, Label string
	Array       bool
	Optional    bool
}

var documents = []Document{
	{Kind: "invoice_xml", OperationID: "ObterXmlNotaFiscalAction", JSONFields: []DocumentField{{Name: "xmlNfe", Label: "xml", Optional: true}, {Name: "xmlCancelamento", Label: "cancellation_xml", Optional: true}}},
	{Kind: "invoice_link", OperationID: "ObterLinkNotaFiscalAction", JSONFields: []DocumentField{{Name: "link"}}},
	{Kind: "invoice_proof", OperationID: InvoiceDocument},
	{Kind: "shipment_group_labels", OperationID: "ObterEtiquetasAgrupamentoAction", JSONFields: []DocumentField{{Name: "urls", Array: true}}},
	{Kind: "shipment_labels", OperationID: "ObterEtiquetasExpedicaoAgrupamentoAction", JSONFields: []DocumentField{{Name: "urls", Array: true}}},
}

func Documents() []Document {
	result := slices.Clone(documents)
	for i := range result {
		result[i].JSONFields = slices.Clone(result[i].JSONFields)
	}
	return result
}

func (o Operation) Document() (Document, bool) { return DocumentByOperation(o.ID) }

func DocumentByOperation(operationID string) (Document, bool) {
	for _, document := range documents {
		if document.OperationID == operationID {
			document.JSONFields = slices.Clone(document.JSONFields)
			return document, true
		}
	}
	return Document{}, false
}

func (d Document) Binary() bool { return len(d.JSONFields) == 0 }
