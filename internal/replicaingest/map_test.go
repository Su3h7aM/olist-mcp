package replicaingest

import (
	"encoding/json"
	"testing"
)

func has(skipped []string, name string) bool {
	for _, text := range skipped {
		if text == name {
			return true
		}
	}
	return false
}

func TestMapProductList(test *testing.T) {
	raw := json.RawMessage(`{
		"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S",
		"situacao": "A", "dataCriacao": "2024-01-02 10:00:00",
		"dataAlteracao": "2024-02-03T10:00:00-03:00",
		"unidade": "un", "gtin": "789123",
		"precos": {"preco": 19.996, "precoPromocional": 9.9, "precoCusto": null},
		"estoque": {"localizacao": "A1"},
		"tipoVariacao": "N",
		"zzz": "drift"
	}`)
	mapped, res, err := MapProductList(raw)
	if err != nil {
		test.Fatal(err)
	}
	row := mapped.Row
	if row.ID != 100 || *row.SKU != "SKU-1" || *row.Descricao != "Widget" {
		test.Fatalf("key fields: %+v", row)
	}
	if *row.PrecoCents != 2000 {
		test.Fatalf("preco rounding: got %d want 2000", *row.PrecoCents)
	}
	if *row.PrecoPromocionalCents != 990 {
		test.Fatalf("promo: got %d want 990", *row.PrecoPromocionalCents)
	}
	if row.PrecoCustoCents != nil {
		test.Fatalf("null money must stay NULL, got %d", *row.PrecoCustoCents)
	}
	if *row.DataCriacao != "2024-01-02T10:00:00-03:00" {
		test.Fatalf("dataCriacao: got %q", *row.DataCriacao)
	}
	if *row.DataAlteracao != "2024-02-03T10:00:00-03:00" {
		test.Fatalf("dataAlteracao offset: got %q", *row.DataAlteracao)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if !row.Present["preco_cents"] || row.Present["observacoes"] {
		test.Fatalf("presence flags wrong: %v", row.Present)
	}
}

func TestMapProductListBadEnum(test *testing.T) {
	raw := json.RawMessage(`{"id": 1, "tipo": "Z", "situacao": "A"}`)
	if _, _, err := MapProductList(raw); err == nil {
		test.Fatal("tipo Z must be rejected")
	}
	raw = json.RawMessage(`{"id": 1, "tipo": "S", "situacao": "X"}`)
	if _, _, err := MapProductList(raw); err == nil {
		test.Fatal("situacao X must be rejected")
	}
}

func TestMapProductDetail(test *testing.T) {
	raw := json.RawMessage(`{
		"id": 100, "sku": "SKU-1", "descricao": "Widget Pro",
		"descricaoComplementar": "big", "tipo": "V", "tipoVariacao": "P",
		"situacao": "A", "unidade": "un", "unidadePorCaixa": "CX",
		"ncm": "1234", "gtin": "789", "origem": 1,
		"codigoListaServicos": "CLS", "garantia": "12m", "observacoes": "obs",
		"categoria": {"id": 5, "nome": "Cat", "caminhoCompleto": "All > Cat", "extra": 1},
		"marca": {"id": 6, "nome": "Brand"},
		"produtoPai": {"id": 99, "sku": "P", "descricao": "Pai", "tipo": "P"},
		"precos": {"preco": 10, "precoCusto": 6.5, "precoCustoMedio": 7.256, "precoPromocional": 9, "bogus": 1},
		"estoque": {"controlar": true, "sobEncomenda": false, "diasPreparacao": 2, "localizacao": "B2", "minimo": 1, "maximo": 9, "quantidade": 4.5},
		"dimensoes": {"altura": 1.5, "comprimento": 2, "diametro": 0.5, "largura": 3, "pesoBruto": 1.1, "pesoLiquido": 1.0, "quantidadeVolumes": 2, "embalagem": {"id": 3, "tipo": 2, "descricao": "Caixa"}},
		"seo": {"descricao": "d", "keywords": ["k1", "k2"], "linkVideo": "v", "slug": "s", "titulo": "T"},
		"tributacao": {"classeIPI": "99", "gtinEmbalagem": "g", "valorIPIFixo": 1.236},
		"fornecedores": [{"id": 200, "nome": "Sup", "codigoProdutoNoFornecedor": "S1"}],
		"variacoes": [{"id": 11, "descricao": " Azul ", "sku": "V-1", "gtin": "g1", "precos": {"preco": 12}, "estoque": {"quantidade": 2}, "grade": [{"chave": "cor", "valor": "azul"}]}],
		"kit": [{"produto": {"id": 101}, "quantidade": 2}],
		"producao": {"etapas": ["cut"], "produtos": [{"produto": {"id": 102}, "quantidade": 1}]},
		"anexos": [{"id": 40, "externo": true, "url": "http://x"}],
		"tags": [{"id": 30, "nome": "Tag", "idGrupoTag": 31, "nomeGrupoTag": "Grp"}],
		"custos": [{"data": "2024-06-01", "precoCusto": 5, "precoVenda": 10, "custoMedio": 5, "impostosRecuperaveis": 1, "saldoAnterior": 2, "saldoAtual": 7}],
		"mystery": 1
	}`)
	detail, res, err := MapProductDetail(raw)
	if err != nil {
		test.Fatal(err)
	}
	row := detail.Row
	if *row.Origem != "1" {
		test.Fatalf("origem int must normalize to TEXT: %q", *row.Origem)
	}
	if *row.TributacaoValorIPIFixoCents != 124 {
		test.Fatalf("ipi fixo rounding: got %d want 124", *row.TributacaoValorIPIFixoCents)
	}
	if *row.PrecoCustoMedioCents != 726 {
		test.Fatalf("custo medio rounding: got %d want 726", *row.PrecoCustoMedioCents)
	}
	if *row.CategoriaID != 5 || *row.MarcaID != 6 || *row.ProdutoPaiID != 99 {
		test.Fatalf("refs: %+v", row)
	}
	if len(detail.Variations) != 1 || len(detail.Grades) != 1 || detail.Grades[0].Position != 0 {
		test.Fatalf("variations/grades: %+v %+v", detail.Variations, detail.Grades)
	}
	if len(detail.Suppliers) != 1 || *detail.Suppliers[0].SupplierContactID != 200 {
		test.Fatalf("suppliers: %+v", detail.Suppliers)
	}
	if len(detail.Kit) != 1 || len(detail.ProductionItems) != 1 || len(detail.ProductionSteps) != 1 {
		test.Fatalf("kit/production: %+v %+v %+v", detail.Kit, detail.ProductionItems, detail.ProductionSteps)
	}
	if len(detail.Attachments) != 1 || len(detail.Tags) != 1 || len(detail.Keywords) != 2 || len(detail.Costs) != 1 {
		test.Fatalf("children: att=%d tags=%d kw=%v costs=%d", len(detail.Attachments), len(detail.Tags), detail.Keywords, len(detail.Costs))
	}
	if detail.Costs[0].RecordedOn != "2024-06-01" {
		test.Fatalf("cost date: %q", detail.Costs[0].RecordedOn)
	}
	for _, want := range []string{"mystery", "categoria.extra", "precos.bogus"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if len(detail.Stubs) < 5 {
		test.Fatalf("expected stubs for categoria, marca, pai, kit, producao, tags; got %d", len(detail.Stubs))
	}
}

func TestMapProductDetailBadEnums(test *testing.T) {
	for _, body := range []string{
		`{"id": 1, "origem": "9"}`,
		`{"id": 1, "tipoVariacao": "X"}`,
		`{"id": 1, "dimensoes": {"embalagem": {"tipo": 9}}}`,
	} {
		if _, _, err := MapProductDetail(json.RawMessage(body)); err == nil {
			test.Fatalf("must reject %s", body)
		}
	}
}

func TestMapContactList(test *testing.T) {
	raw := json.RawMessage(`{
		"id": 900, "codigo": "C1", "nome": "ACME", "fantasia": "Acme",
		"cpfCnpj": "123", "rg": "r", "inscricaoEstadual": "ie",
		"email": "a@b.c", "celular": "c", "telefone": "t",
		"tipoPessoa": "J", "situacao": "B", "statusCrm": "C",
		"dataCriacao": "2024-01-02 10:00:00", "dataAtualizacao": "2024-03-04 10:00:00",
		"endereco": {"endereco": "Rua", "numero": "10", "complemento": "s", "bairro": "b", "municipio": "m", "uf": "SP", "cep": "0", "pais": "BR", "x": 1},
		"vendedor": {"id": 50, "nome": "Sam"},
		"contatos": [{"id": 1, "nome": "deferred"}],
		"tipos": [{"id": 3}],
		"nope": 1
	}`)
	mapped, res, err := MapContactList(raw)
	if err != nil {
		test.Fatal(err)
	}
	row := mapped.Row
	if *row.Nome != "ACME" || *row.EnderecoUF != "SP" || *row.SellerID != 50 {
		test.Fatalf("row: %+v", row)
	}
	if *row.DataCriacao != "2024-01-02T10:00:00-03:00" {
		test.Fatalf("dataCriacao: %q", *row.DataCriacao)
	}
	for _, want := range []string{"nope", "endereco.x", "vendedor.nome"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if len(mapped.Stubs) != 1 || mapped.Stubs[0].Table != "sellers" {
		test.Fatalf("stubs: %+v", mapped.Stubs)
	}
}

func TestMapContactDetail(test *testing.T) {
	raw := json.RawMessage(`{
		"id": 900, "nome": "ACME", "tipoPessoa": "J", "situacao": "A", "statusCrm": "L",
		"inscricaoMunicipal": "im", "emailNfe": "n@b.c", "telefoneAdicional": "t2",
		"site": "http://a", "cpfMae": "1", "cpfPai": "2", "nomeMae": "M", "nomePai": "P",
		"dataNascimento": "1990-05-06", "estadoCivil": 2, "naturalidade": "SP",
		"profissao": "dev", "sexo": "feminino", "limiteCredito": 100.51,
		"regimeTributario": 1, "observacoes": "o", "observacoesDoContato": "oc",
		"enderecoCobranca": {"endereco": "Rua C", "uf": "RJ"},
		"contatos": [{"id": 1, "nome": "Ana", "email": "a@x", "telefone": "t", "ramal": "r", "setor": "s", "zz": 1}, {"nome": "noid"}],
		"tipos": [{"id": 3, "descricao": "Cliente"}, {"descricao": "noid"}]
	}`)
	detail, res, err := MapContactDetail(raw)
	if err != nil {
		test.Fatal(err)
	}
	row := detail.Row
	if *row.DataNascimento != "1990-05-06" {
		test.Fatalf("DATE must pass through: %q", *row.DataNascimento)
	}
	if *row.LimiteCreditoCents != 10051 {
		test.Fatalf("limite rounding: got %d want 10051", *row.LimiteCreditoCents)
	}
	if *row.EnderecoCobrancaUF != "RJ" {
		test.Fatalf("cobranca: %+v", row)
	}
	if len(detail.Persons) != 1 || *detail.Persons[0].Nome != "Ana" {
		test.Fatalf("persons: %+v", detail.Persons)
	}
	if len(detail.TypeLinks) != 1 {
		test.Fatalf("types: %+v", detail.TypeLinks)
	}
	for _, want := range []string{"contatos.zz", "contatos.id", "tipos.id"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapContactDetailBadEnums(test *testing.T) {
	for _, body := range []string{
		`{"id": 1, "sexo": "x"}`,
		`{"id": 1, "estadoCivil": 9}`,
		`{"id": 1, "regimeTributario": 9}`,
		`{"id": 1, "tipoPessoa": "Z"}`,
	} {
		if _, _, err := MapContactDetail(json.RawMessage(body)); err == nil {
			test.Fatalf("must reject %s", body)
		}
	}
}

func TestMapStockItem(test *testing.T) {
	raw := json.RawMessage(`{
		"idProduto": 500, "sku": "S500", "nome": "Stock Widget",
		"saldo": 10, "reservado": 2, "disponivel": 8, "localizacao": "L1",
		"depositos": [{"id": 7, "nome": "Main", "desconsiderar": false, "saldo": 10, "reservado": 2, "disponivel": 8, "empresa": "ACME"}],
		"bogus": 1
	}`)
	stockItem, stubs, res, err := MapStockItem(raw)
	if err != nil {
		test.Fatal(err)
	}
	if stockItem.ProductID != 500 || len(stockItem.Deposits) != 1 {
		test.Fatalf("item: %+v", stockItem)
	}
	deposit := stockItem.Deposits[0]
	if *deposit.Saldo != 10 || *deposit.Disponivel != 8 || *deposit.Desconsiderar != 0 {
		test.Fatalf("deposit: %+v", deposit)
	}
	if len(stubs) != 1 || stubs[0].Table != "deposits" {
		test.Fatalf("stubs: %+v", stubs)
	}
	for _, want := range []string{"saldo", "reservado", "disponivel", "depositos.empresa", "bogus"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapCostItem(test *testing.T) {
	costPoint, _, err := MapCostItem(json.RawMessage(`{"data": "2024-06-01T10:00:00-03:00", "precoCusto": 5.256, "saldoAnterior": 2, "saldoAtual": 7}`))
	if err != nil {
		test.Fatal(err)
	}
	if costPoint.RecordedOn != "2024-06-01T10:00:00-03:00" {
		test.Fatalf("recorded_on: %q", costPoint.RecordedOn)
	}
	if *costPoint.CostCents != 526 {
		test.Fatalf("cost rounding: got %d want 526", *costPoint.CostCents)
	}
	if _, _, err := MapCostItem(json.RawMessage(`{"precoCusto": 1}`)); err == nil {
		test.Fatal("cost without data must fail")
	}
	if _, _, err := MapCostItem(json.RawMessage(`{"data": "not a date"}`)); err == nil {
		test.Fatal("unparseable date must fail")
	}
}
