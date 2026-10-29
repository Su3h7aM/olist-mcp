package replicasync

import (
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// Stage2Endpoints returns the quote, shipment and CRM case specifications.
func Stage2Endpoints() []Endpoint {
	return []Endpoint{
		{
			Name:   "quotes",
			Stage:  2,
			Path:   "/orcamentos",
			Paged:  true,
			Items:  "itens",
			Write:  replicaingest.WriteQuoteList,
			Detail: &Detail{PathTemplate: "/orcamentos/{id}", IDField: "id", Write: replicaingest.WriteQuoteDetail},
		},
		{
			Name:   "separations",
			Stage:  2,
			Path:   "/separacao",
			Paged:  true,
			Items:  "itens",
			Write:  replicaingest.WriteShipmentSeparationList,
			Detail: &Detail{PathTemplate: "/separacao/{id}", IDField: "id", Write: replicaingest.WriteShipmentSeparationDetail},
		},
		{
			Name:   "shipment_groups",
			Stage:  2,
			Path:   "/expedicao",
			Paged:  true,
			Items:  "itens",
			Write:  replicaingest.WriteShipmentGroupList,
			Detail: &Detail{PathTemplate: "/expedicao/{id}", IDField: "id", Write: replicaingest.WriteShipmentGroupDetail},
		},
		{
			Name:   "crm_cases",
			Stage:  2,
			Path:   "/crm/assuntos",
			Paged:  true,
			Items:  "itens",
			Write:  replicaingest.WriteCRMCaseList,
			Detail: &Detail{PathTemplate: "/crm/assuntos/{id}", IDField: "id", Write: replicaingest.WriteCRMCaseDetail},
		},
	}
}
