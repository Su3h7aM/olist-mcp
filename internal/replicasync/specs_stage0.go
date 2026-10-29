package replicasync

import "github.com/su3h7am/olist-mcp/internal/replicaingest"

// Stage0Endpoints lists the Stage 0 dimension endpoints that have an exported
// replicaingest writer. Endpoints without a writer are omitted.
func Stage0Endpoints() []Endpoint {
	return []Endpoint{
		{
			Name:  "contact_types",
			Stage: 0,
			Path:  "/contatos/tipos",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteContactTypeList,
		},
		{
			Name:  "users",
			Stage: 0,
			Path:  "/usuarios",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteDimensionUserList,
		},
		{
			Name:  "deposits",
			Stage: 0,
			Path:  "/depositos",
			Write: replicaingest.WriteDepositList,
			Detail: &Detail{
				PathTemplate: "/depositos/{id}",
				IDField:      "id",
				Write:        replicaingest.WriteDepositDetail,
			},
		},
		{
			Name:  "receipt_means",
			Stage: 0,
			Path:  "/meios-recebimento",
			Items: "itens",
			Write: replicaingest.WriteDimensionReceiptMeanList,
		},
		{
			Name:   "categories",
			Stage:  0,
			Path:   "/categorias/todas",
			Single: true,
			Write:  replicaingest.WriteCategoryTree,
			Detail: &Detail{
				PathTemplate: "/categorias/{id}",
				IDField:      "id",
				Write:        replicaingest.WriteCategoryDetail,
			},
		},
		{
			Name:  "brands",
			Stage: 0,
			Path:  "/marcas",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteBrandList,
		},
		{
			Name:  "tags",
			Stage: 0,
			Path:  "/tags",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteTagList,
		},
		{
			Name:  "tag_groups",
			Stage: 0,
			Path:  "/grupos-tags",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteTagGroupList,
		},
		{
			Name:  "sellers",
			Stage: 0,
			Path:  "/vendedores",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteSellerList,
		},
		{
			Name:  "bank_accounts",
			Stage: 0,
			Path:  "/contas-bancarias",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteDimensionBankAccountList,
		},
		{
			Name:  "financial_accounts",
			Stage: 0,
			Path:  "/contas-financeiras",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteDimensionFinancialAccountList,
		},
		{
			Name:   "account_info",
			Stage:  0,
			Path:   "/info",
			Single: true,
			Write:  replicaingest.WriteDimensionAccountInfo,
		},
		{
			Name:  "services",
			Stage: 0,
			Path:  "/servicos",
			Paged: true,
			Items: "itens",
			Write: replicaingest.WriteDimensionServiceList,
			Detail: &Detail{
				PathTemplate: "/servicos/{id}",
				IDField:      "id",
				Write:        replicaingest.WriteDimensionServiceDetail,
			},
		},
		{
			Name:  "crm_stages",
			Stage: 0,
			Path:  "/crm/estagios",
			Paged: true,
			Write: replicaingest.WriteDimensionCRMStageList,
			Detail: &Detail{
				PathTemplate: "/crm/estagios/{id}",
				IDField:      "id",
				Write:        replicaingest.WriteDimensionCRMStageDetail,
			},
		},
		{
			Name:  "quote_templates",
			Stage: 0,
			Path:  "/orcamentos/modelos",
			Write: replicaingest.WriteQuoteTemplate,
		},
	}
}
