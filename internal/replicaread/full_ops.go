package replicaread

import (
	"context"
	"fmt"
	"strconv"
)

func opsCopyText(out, record map[string]any, pairs ...string) {
	for index := 0; index+1 < len(pairs); index += 2 {
		putText(out, record, pairs[index], pairs[index+1])
	}
}

func opsSaleRef(record map[string]any) (map[string]any, bool) {
	id, ok := intColumn(record, "venda_id")
	if !ok {
		return nil, false
	}
	sale := map[string]any{"id": id}
	putInt(sale, record, "venda_numero", "numero")
	putText(sale, record, "venda_data", "data")
	putInt(sale, record, "venda_situacao", "situacao")
	return sale, true
}

func opsSeparationInvoice(record map[string]any) (map[string]any, bool) {
	id, ok := intColumn(record, "nota_id")
	if !ok {
		return nil, false
	}
	invoice := map[string]any{"id": id}
	putInt(invoice, record, "nota_numero", "numero")
	putText(invoice, record, "nota_data_emissao", "dataEmissao")
	putInt(invoice, record, "nota_situacao", "situacao")
	return invoice, true
}

func opsCRMClient(record map[string]any) (map[string]any, bool) {
	id, ok := intColumn(record, "cliente_id")
	if !ok {
		return nil, false
	}
	client := map[string]any{"id": id}
	opsCopyText(client, record,
		"cliente_nome", "nome", "cliente_codigo", "codigo", "cliente_fantasia", "fantasia",
		"cliente_cpf_cnpj", "cpfCnpj", "cliente_inscricao_estadual", "inscricaoEstadual",
		"cliente_rg", "rg", "cliente_telefone", "telefone", "cliente_celular", "celular",
		"cliente_email", "email", "cliente_tipo_pessoa", "tipoPessoa", "cliente_status_crm", "statusCrm")
	contact := map[string]any{}
	opsCopyText(contact, record,
		"cliente_pessoa_nome", "nome", "cliente_pessoa_telefone", "telefone",
		"cliente_pessoa_email", "email", "cliente_pessoa_ramal", "ramal",
		"cliente_pessoa_departamento", "departamento")
	if len(contact) > 0 {
		client["pessoaContato"] = contact
	}
	address := map[string]any{}
	opsCopyText(address, record,
		"cliente_endereco_logradouro", "endereco", "cliente_endereco_numero", "numero",
		"cliente_endereco_complemento", "complemento", "cliente_endereco_bairro", "bairro",
		"cliente_endereco_municipio", "municipio", "cliente_endereco_cep", "cep",
		"cliente_endereco_uf", "uf", "cliente_endereco_pais", "pais")
	if len(address) > 0 {
		client["endereco"] = address
	}
	return client, true
}

func opsNextAction(record map[string]any) map[string]any {
	action := map[string]any{}
	opsCopyText(action, record,
		"proxima_acao_descricao", "descricao", "proxima_acao_tipo", "tipo", "proxima_acao_data", "data")
	return action
}

func opsShipmentVolume(record map[string]any) map[string]any {
	volume := map[string]any{}
	embalagem := map[string]any{}
	putInt(embalagem, record, "volume_embalagem_id", "id")
	putInt(embalagem, record, "volume_embalagem_tipo", "tipo")
	putText(embalagem, record, "volume_embalagem_descricao", "descricao")
	if len(embalagem) > 0 {
		volume["embalagem"] = embalagem
	}
	putFloat(volume, record, "volume_largura", "largura")
	putFloat(volume, record, "volume_altura", "altura")
	putFloat(volume, record, "volume_comprimento", "comprimento")
	putFloat(volume, record, "volume_diametro", "diametro")
	putFloat(volume, record, "volume_peso_bruto", "pesoBruto")
	putInt(volume, record, "volume_quantidade_volumes", "quantidadeVolumes")
	return volume
}

func opsListProjection(kind string) projectionFields {
	return func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
		out := map[string]any{}
		putInt(out, row, "id", "id")
		switch kind {
		case "separacao":
			if v, ok := intColumn(row, "situacao"); ok {
				out["situacao"] = strconv.FormatInt(v, 10)
			}
			opsCopyText(out, row, "data_criacao", "dataCriacao", "data_checkout", "dataCheckout", "data_emissao", "dataEmissao", "data_separacao", "dataSeparacao", "obj_origem_vinc", "objOrigemVinc")
			putInt(out, row, "id_origem_vinc", "idOrigemVinc")
			opsSeparationRefs(out, row)
		case "expedicao":
			opsCopyText(out, row, "identificacao", "identificacao", "data", "data")
			putInt(out, row, "quantidade_objetos", "quantidadeObjetos")
			putInt(out, row, "forma_envio_id", "formaEnvio")
		case "crm/assuntos":
			opsCRMFields(out, row, true)
		case "ordem-servico":
			opsCopyText(out, row, "numero_ordem_servico", "numeroOrdemServico", "situacao", "situacao", "data", "data", "data_prevista", "dataPrevista")
			putInt(out, row, "contato_id", "cliente")
		}
		return out, nil
	}
}

func opsSeparationRefs(out, row map[string]any) {
	putInt(out, row, "cliente_id", "cliente")
	putInt(out, row, "ecommerce_id", "ecommerce")
	putInt(out, row, "forma_envio_id", "formaEnvio")
	if v, ok := opsSaleRef(row); ok {
		out["venda"] = v
	}
	if v, ok := opsSeparationInvoice(row); ok {
		out["notaFiscal"] = v
	}
}

func opsCRMFields(out, row map[string]any, list bool) {
	putInt(out, row, "id", "id")
	putText(out, row, "assunto", "assunto")
	if client, ok := opsCRMClient(row); ok {
		out["cliente"] = client
	}
	putInt(out, row, "estagio_id", "estagio")
	putFlag(out, row, "estrela", "estrela")
	putFlag(out, row, "arquivado", "arquivado")
	opsCopyText(out, row, "data", "data", "data_atualizacao", "dataAtualizacao")
	if list {
		putInt(out, row, "total_acoes", "totalAcoes")
		putInt(out, row, "total_anotacoes", "totalAnotacoes")
		if action := opsNextAction(row); len(action) > 0 {
			out["proximaAcao"] = action
		}
	}
}

func opsChildren(ctx context.Context, r *Reader, account string, id int64, table, parent, order string) ([]map[string]any, error) {
	return queryChildRows(ctx, r.database, "SELECT * FROM "+table+" WHERE account_id = ? AND "+parent+" = ? ORDER BY "+order, account, id)
}

func opsDetailProjection(kind string) projectionFields {
	return func(ctx context.Context, r *Reader, account string, row map[string]any) (map[string]any, error) {
		id, ok := intColumn(row, "id")
		if !ok {
			return nil, fmt.Errorf("replicaread: missing ops id")
		}
		out := map[string]any{}
		putInt(out, row, "id", "id")
		switch kind {
		case "separacao":
			for _, pair := range [][2]string{{"situacao", "situacao"}, {"situacao_checkout", "situacaoCheckout"}, {"usuario_embalador_id", "idUsuarioEmbalador"}, {"situacao_origem", "situacaoOrigem"}} {
				putInt(out, row, pair[0], pair[1])
			}
			opsCopyText(out, row, "forma_frete", "formaFrete", "obj_origem", "objOrigem", "data_criacao", "dataCriacao", "data_separacao", "dataSeparacao", "data_checkout", "dataCheckout", "volumes", "volumes")
			opsSeparationRefs(out, row)
			children, err := opsChildren(ctx, r, account, id, "separation_items", "separation_id", "position")
			if err != nil {
				return nil, err
			}
			items := []any{}
			for _, c := range children {
				m := map[string]any{}
				putInt(m, c, "product_id", "produto")
				putFloat(m, c, "quantidade", "quantidade")
				opsCopyText(m, c, "unidade", "unidade", "localizacao", "localizacao", "info_adicional", "infoAdicional")
				items = append(items, m)
			}
			if len(items) > 0 {
				out["itens"] = items
			}
		case "expedicao":
			opsCopyText(out, row, "identificacao", "identificacao", "data", "data")
			putInt(out, row, "forma_envio_id", "formaEnvio")
			children, err := opsChildren(ctx, r, account, id, "shipment_items", "group_id", "expedition_id")
			if err != nil {
				return nil, err
			}
			items := []any{}
			for _, c := range children {
				m := map[string]any{}
				putInt(m, c, "expedition_id", "id")
				putInt(m, c, "id_objeto", "idObjeto")
				opsCopyText(m, c, "data", "data", "data_emissao", "dataEmissao", "situacao", "situacao", "tipo_objeto", "tipoObjeto")
				putInt(m, c, "destinatario_id", "destinatario")
				putInt(m, c, "nota_id", "notaFiscal")
				putInt(m, c, "venda_id", "venda")
				if v := opsShipmentVolume(c); len(v) > 0 {
					m["volume"] = v
				}
				logistics := map[string]any{}
				opsCopyText(logistics, c, "logistica_codigo_rastreio", "codigoRastreio", "logistica_url_rastreio", "urlRastreio")
				putFlag(logistics, c, "logistica_possui_valor_declarado", "possuiValorDeclarado")
				putMoney(logistics, c, "logistica_valor_declarado_cents", "valorDeclarado")
				putFlag(logistics, c, "logistica_possui_aviso_recebimento", "possuiAvisoRecebimento")
				putInt(logistics, c, "logistica_forma_frete_id", "formaFrete")
				putInt(logistics, c, "logistica_transportador_id", "transportador")
				if len(logistics) > 0 {
					m["logistica"] = logistics
				}
				items = append(items, m)
			}
			if len(items) > 0 {
				out["expedicoes"] = items
			}
		case "crm/assuntos":
			opsCRMFields(out, row, false)
			actions, err := opsChildren(ctx, r, account, id, "crm_actions", "case_id", "action_id")
			if err != nil {
				return nil, err
			}
			items := []any{}
			for _, c := range actions {
				m := map[string]any{}
				putInt(m, c, "action_id", "id")
				opsCopyText(m, c, "descricao", "descricao", "data_criacao", "dataCriacao", "tipo_data", "tipoData", "data", "data", "data_concluida", "dataConcluida")
				putFlag(m, c, "acao_concluida", "acaoConcluida")
				putInt(m, c, "usuario_id", "idUsuario")
				putInt(m, c, "responsavel_id", "idUsuarioResponsavel")
				items = append(items, m)
			}
			if len(items) > 0 {
				out["acoesRecentes"] = map[string]any{"itens": items}
			}
			notes, err := opsChildren(ctx, r, account, id, "crm_notes", "case_id", "note_id")
			if err != nil {
				return nil, err
			}
			items = []any{}
			for _, c := range notes {
				m := map[string]any{}
				putInt(m, c, "note_id", "id")
				opsCopyText(m, c, "data", "data", "anotacao", "anotacao")
				putInt(m, c, "usuario_id", "usuario")
				items = append(items, m)
			}
			if len(items) > 0 {
				out["anotacoesRecentes"] = map[string]any{"itens": items}
			}
		case "ordem-servico":
			opsCopyText(out, row, "situacao", "situacao", "data", "data", "data_prevista", "dataPrevista", "data_conclusao", "dataConclusao", "total_servicos", "totalServicos", "total_ordem_servico", "totalOrdemServico", "total_pecas", "totalPecas", "numero_ordem_servico", "numeroOrdemServico", "equipamento", "equipamento", "equipamento_serie", "equipamentoSerie", "descricao_problema", "descricaoProblema", "observacoes", "observacoes", "observacoes_servico", "observacoesServico", "observacoes_internas", "observacoesInternas", "desconto", "desconto", "id_local_prestacao", "idLocalPrestacao", "tecnico", "tecnico")
			putFlag(out, row, "orcar", "orcar")
			putFlag(out, row, "orcado", "orcado")
			putFloat(out, row, "alq_comissao", "alqComissao")
			putMoney(out, row, "vlr_comissao_cents", "vlrComissao")
			for _, pair := range [][2]string{{"id_forma", "idForma"}, {"id_conta_contabil", "idContaContabil"}, {"lista_preco_id", "idListaPreco"}, {"deposito_id", "idDeposito"}, {"contato_id", "contato"}, {"vendedor_id", "vendedor"}, {"categoria_id", "categoria"}, {"forma_recebimento_id", "formaRecebimento"}} {
				putInt(out, row, pair[0], pair[1])
			}
		}
		return out, nil
	}
}

func init() {
	register("separacao", projection{list: opsListProjection("separacao"), detail: opsDetailProjection("separacao"), refs: []refSpec{
		{path: []string{"cliente"}, target: "contatos"}, {path: []string{"ecommerce"}, target: "sales_channels"}, {path: []string{"formaEnvio"}, target: "shipping_methods"}, {path: []string{"idUsuarioEmbalador"}, target: "users"}, {path: []string{"itens", "produto"}, target: "produtos"}, {path: []string{"venda"}, idKey: "id", target: "pedidos"}, {path: []string{"notaFiscal"}, idKey: "id", target: "notas"},
	}})
	register("expedicao", projection{list: opsListProjection("expedicao"), detail: opsDetailProjection("expedicao"), refs: []refSpec{
		{path: []string{"formaEnvio"}, target: "shipping_methods"}, {path: []string{"expedicoes", "destinatario"}, target: "contatos"}, {path: []string{"expedicoes", "notaFiscal"}, target: "notas"}, {path: []string{"expedicoes", "venda"}, target: "pedidos"}, {path: []string{"expedicoes", "logistica", "formaFrete"}, target: "freight_methods"}, {path: []string{"expedicoes", "logistica", "transportador"}, target: "carriers"},
	}})
	register("crm/assuntos", projection{list: opsListProjection("crm/assuntos"), detail: opsDetailProjection("crm/assuntos"), refs: []refSpec{
		{path: []string{"estagio"}, target: "crm/estagios"}, {path: []string{"acoesRecentes", "itens", "idUsuario"}, target: "users"}, {path: []string{"acoesRecentes", "itens", "idUsuarioResponsavel"}, target: "users"}, {path: []string{"anotacoesRecentes", "itens", "usuario"}, target: "users"},
	}})
	register("ordem-servico", projection{list: opsListProjection("ordem-servico"), detail: opsDetailProjection("ordem-servico"), refs: []refSpec{
		{path: []string{"cliente"}, target: "contatos"}, {path: []string{"contato"}, target: "contatos"}, {path: []string{"vendedor"}, target: "contatos"}, {path: []string{"categoria"}, target: "revenue_expense_categories"}, {path: []string{"formaRecebimento"}, target: "receipt_methods"},
	}})
}
