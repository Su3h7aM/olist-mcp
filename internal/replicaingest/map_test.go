package replicaingest

import (
	"encoding/json"
	"testing"
)

func has(skipped []string, name string) bool {
	for _, s := range skipped {
		if s == name {
			return true
		}
	}
	return false
}

func TestMapProductList(t *testing.T) {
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
	m, res, err := MapProductList(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := m.Row
	if r.ID != 100 || *r.SKU != "SKU-1" || *r.Descricao != "Widget" {
		t.Fatalf("key fields: %+v", r)
	}
	if *r.PrecoCents != 2000 {
		t.Fatalf("preco rounding: got %d want 2000", *r.PrecoCents)
	}
	if *r.PrecoPromocionalCents != 990 {
		t.Fatalf("promo: got %d want 990", *r.PrecoPromocionalCents)
	}
	if r.PrecoCustoCents != nil {
		t.Fatalf("null money must stay NULL, got %d", *r.PrecoCustoCents)
	}
	if *r.DataCriacao != "2024-01-02T10:00:00-03:00" {
		t.Fatalf("dataCriacao: got %q", *r.DataCriacao)
	}
	if *r.DataAlteracao != "2024-02-03T10:00:00-03:00" {
		t.Fatalf("dataAlteracao offset: got %q", *r.DataAlteracao)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if !r.Present["preco_cents"] || r.Present["observacoes"] {
		t.Fatalf("presence flags wrong: %v", r.Present)
	}
}

func TestMapProductListBadEnum(t *testing.T) {
	raw := json.RawMessage(`{"id": 1, "tipo": "Z", "situacao": "A"}`)
	if _, _, err := MapProductList(raw); err == nil {
		t.Fatal("tipo Z must be rejected")
	}
	raw = json.RawMessage(`{"id": 1, "tipo": "S", "situacao": "X"}`)
	if _, _, err := MapProductList(raw); err == nil {
		t.Fatal("situacao X must be rejected")
	}
}

func TestMapProductDetail(t *testing.T) {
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
	d, res, err := MapProductDetail(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Row
	if *r.Origem != "1" {
		t.Fatalf("origem int must normalize to TEXT: %q", *r.Origem)
	}
	if *r.TributacaoValorIPIFixoCents != 124 {
		t.Fatalf("ipi fixo rounding: got %d want 124", *r.TributacaoValorIPIFixoCents)
	}
	if *r.PrecoCustoMedioCents != 726 {
		t.Fatalf("custo medio rounding: got %d want 726", *r.PrecoCustoMedioCents)
	}
	if *r.CategoriaID != 5 || *r.MarcaID != 6 || *r.ProdutoPaiID != 99 {
		t.Fatalf("refs: %+v", r)
	}
	if len(d.Variations) != 1 || len(d.Grades) != 1 || d.Grades[0].Position != 0 {
		t.Fatalf("variations/grades: %+v %+v", d.Variations, d.Grades)
	}
	if len(d.Suppliers) != 1 || *d.Suppliers[0].SupplierContactID != 200 {
		t.Fatalf("suppliers: %+v", d.Suppliers)
	}
	if len(d.Kit) != 1 || len(d.ProductionItems) != 1 || len(d.ProductionSteps) != 1 {
		t.Fatalf("kit/production: %+v %+v %+v", d.Kit, d.ProductionItems, d.ProductionSteps)
	}
	if len(d.Attachments) != 1 || len(d.Tags) != 1 || len(d.Keywords) != 2 || len(d.Costs) != 1 {
		t.Fatalf("children: att=%d tags=%d kw=%v costs=%d", len(d.Attachments), len(d.Tags), d.Keywords, len(d.Costs))
	}
	if d.Costs[0].RecordedOn != "2024-06-01" {
		t.Fatalf("cost date: %q", d.Costs[0].RecordedOn)
	}
	for _, want := range []string{"mystery", "categoria.extra", "precos.bogus"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if len(d.Stubs) < 5 {
		t.Fatalf("expected stubs for categoria, marca, pai, kit, producao, tags; got %d", len(d.Stubs))
	}
}

func TestMapProductDetailBadEnums(t *testing.T) {
	for _, body := range []string{
		`{"id": 1, "origem": "9"}`,
		`{"id": 1, "tipoVariacao": "X"}`,
		`{"id": 1, "dimensoes": {"embalagem": {"tipo": 9}}}`,
	} {
		if _, _, err := MapProductDetail(json.RawMessage(body)); err == nil {
			t.Fatalf("must reject %s", body)
		}
	}
}

func TestMapContactList(t *testing.T) {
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
	m, res, err := MapContactList(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := m.Row
	if *r.Nome != "ACME" || *r.EnderecoUF != "SP" || *r.SellerID != 50 {
		t.Fatalf("row: %+v", r)
	}
	if *r.DataCriacao != "2024-01-02T10:00:00-03:00" {
		t.Fatalf("dataCriacao: %q", *r.DataCriacao)
	}
	for _, want := range []string{"nope", "endereco.x", "vendedor.nome"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if len(m.Stubs) != 1 || m.Stubs[0].Table != "sellers" {
		t.Fatalf("stubs: %+v", m.Stubs)
	}
}

func TestMapContactDetail(t *testing.T) {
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
	d, res, err := MapContactDetail(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Row
	if *r.DataNascimento != "1990-05-06" {
		t.Fatalf("DATE must pass through: %q", *r.DataNascimento)
	}
	if *r.LimiteCreditoCents != 10051 {
		t.Fatalf("limite rounding: got %d want 10051", *r.LimiteCreditoCents)
	}
	if *r.EnderecoCobrancaUF != "RJ" {
		t.Fatalf("cobranca: %+v", r)
	}
	if len(d.Persons) != 1 || *d.Persons[0].Nome != "Ana" {
		t.Fatalf("persons: %+v", d.Persons)
	}
	if len(d.TypeLinks) != 1 {
		t.Fatalf("types: %+v", d.TypeLinks)
	}
	for _, want := range []string{"contatos.zz", "contatos.id", "tipos.id"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapContactDetailBadEnums(t *testing.T) {
	for _, body := range []string{
		`{"id": 1, "sexo": "x"}`,
		`{"id": 1, "estadoCivil": 9}`,
		`{"id": 1, "regimeTributario": 9}`,
		`{"id": 1, "tipoPessoa": "Z"}`,
	} {
		if _, _, err := MapContactDetail(json.RawMessage(body)); err == nil {
			t.Fatalf("must reject %s", body)
		}
	}
}

func TestMapStockItem(t *testing.T) {
	raw := json.RawMessage(`{
		"idProduto": 500, "sku": "S500", "nome": "Stock Widget",
		"saldo": 10, "reservado": 2, "disponivel": 8, "localizacao": "L1",
		"depositos": [{"id": 7, "nome": "Main", "desconsiderar": false, "saldo": 10, "reservado": 2, "disponivel": 8, "empresa": "ACME"}],
		"bogus": 1
	}`)
	it, stubs, res, err := MapStockItem(raw)
	if err != nil {
		t.Fatal(err)
	}
	if it.ProductID != 500 || len(it.Deposits) != 1 {
		t.Fatalf("item: %+v", it)
	}
	dep := it.Deposits[0]
	if *dep.Saldo != 10 || *dep.Disponivel != 8 || *dep.Desconsiderar != 0 {
		t.Fatalf("deposit: %+v", dep)
	}
	if len(stubs) != 1 || stubs[0].Table != "deposits" {
		t.Fatalf("stubs: %+v", stubs)
	}
	for _, want := range []string{"saldo", "reservado", "disponivel", "depositos.empresa", "bogus"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapCostItem(t *testing.T) {
	cp, _, err := MapCostItem(json.RawMessage(`{"data": "2024-06-01T10:00:00-03:00", "precoCusto": 5.256, "saldoAnterior": 2, "saldoAtual": 7}`))
	if err != nil {
		t.Fatal(err)
	}
	if cp.RecordedOn != "2024-06-01T10:00:00-03:00" {
		t.Fatalf("recorded_on: %q", cp.RecordedOn)
	}
	if *cp.CostCents != 526 {
		t.Fatalf("cost rounding: got %d want 526", *cp.CostCents)
	}
	if _, _, err := MapCostItem(json.RawMessage(`{"precoCusto": 1}`)); err == nil {
		t.Fatal("cost without data must fail")
	}
	if _, _, err := MapCostItem(json.RawMessage(`{"data": "not a date"}`)); err == nil {
		t.Fatal("unparseable date must fail")
	}
}
