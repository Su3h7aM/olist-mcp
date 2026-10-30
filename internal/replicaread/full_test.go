package replicaread

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	_ "modernc.org/sqlite"
)

// decodeObject decodes JSON into plain maps for comparison.
func decodeObject(test *testing.T, raw json.RawMessage) map[string]any {
	test.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		test.Fatal(err)
	}
	return out
}

// normalizeNumbers converts every integer and float in value to float64 so
// that 9080 and 9080.00 compare equal after JSON decoding.
func normalizeNumbers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = normalizeNumbers(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = normalizeNumbers(item)
		}
		return out
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case float64:
		return typed
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return typed.String()
		}
		return parsed
	default:
		return value
	}
}

// collectKeys gathers every key in fields recursively.
func collectKeys(fields map[string]any, into map[string]bool) {
	for key, value := range fields {
		into[key] = true
		if nested, ok := value.(map[string]any); ok {
			collectKeys(nested, into)
		}
		if items, ok := value.([]any); ok {
			for _, item := range items {
				if nested, ok := item.(map[string]any); ok {
					collectKeys(nested, into)
				}
			}
		}
	}
}

// requireDetailShape fails when fields carry an internal or storage-shaped
// key. Every Olist detail key is camelCase without underscores.
func requireDetailShape(test *testing.T, resource string, fields map[string]any) {
	test.Helper()
	keys := map[string]bool{}
	collectKeys(fields, keys)
	forbidden := []string{
		"account_id", "detail_state", "detail_synced_at", "is_stub",
		"synced_at", "list_seen_at", "deleted_at",
	}
	for _, key := range forbidden {
		if keys[key] {
			test.Fatalf("%s: full view leaks internal key %q", resource, key)
		}
	}
	for key := range keys {
		if strings.Contains(key, "_") {
			test.Fatalf("%s: full view leaks storage column %q", resource, key)
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		test.Fatal(err)
	}
	if strings.Contains(string(encoded), "cents") {
		test.Fatalf("%s: full view leaks cents money: %s", resource, encoded)
	}
}

func TestFullProductRoundTrip(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	fixture := json.RawMessage(`{
		"id": 5140, "sku": "SKU-5140", "descricao": "Batedeira Planetaria",
		"descricaoComplementar": "5 litros, inox", "tipo": "S", "situacao": "A",
		"produtoPai": {"id": 5139}, "unidade": "un", "unidadePorCaixa": "CX",
		"ncm": "85167100", "gtin": "7890000000014", "origem": "0",
		"garantia": "12 meses", "observacoes": "Linha 2024",
		"categoria": {"id": 10}, "marca": {"id": 20},
		"dimensoes": {"altura": 35.5, "comprimento": 40.0, "diametro": 0.0,
			"largura": 25.25, "pesoBruto": 8.75, "pesoLiquido": 7.9,
			"quantidadeVolumes": 2,
			"embalagem": {"id": 1, "tipo": 2, "descricao": "Caixa"}},
		"precos": {"preco": 90.8, "precoCusto": 45.5, "precoCustoMedio": 44.0, "precoPromocional": 79.9},
		"estoque": {"controlar": true, "sobEncomenda": false, "diasPreparacao": 3,
			"localizacao": "A-12", "minimo": 2.0, "maximo": 50.0, "quantidade": 30.0},
		"fornecedores": [{"id": 900, "nome": "Fornecedor X", "codigoProdutoNoFornecedor": "FX-1"}],
		"seo": {"titulo": "Batedeira", "descricao": "Batedeira planetaria 5L",
			"keywords": ["batedeira", "planetaria"], "linkVideo": "https://v.example/x", "slug": "batedeira-5l"},
		"tributacao": {"classeIPI": "A", "gtinEmbalagem": "17890000000014", "valorIPIFixo": 1.5},
		"anexos": [{"id": 1, "url": "https://img.example/1.jpg", "externo": true}],
		"variacoes": [{"id": 5141, "descricao": "110V", "sku": "SKU-5140-110", "gtin": "7890000000021",
			"precos": {"preco": 95.0, "precoCusto": 46.0, "precoCustoMedio": 45.0, "precoPromocional": 84.9},
			"estoque": {"controlar": true, "sobEncomenda": false, "diasPreparacao": 2,
				"localizacao": "A-13", "minimo": 1.0, "maximo": 20.0, "quantidade": 10.0},
			"grade": [{"chave": "Voltagem", "valor": "110V"}]}],
		"kit": [{"produto": {"id": 5200}, "quantidade": 2}],
		"producao": {"etapas": ["montar", "embalar"], "produtos": [{"produto": {"id": 5201}, "quantidade": 1}]},
		"codigoListaServicos": "14.01", "tipoVariacao": "N",
		"tags": [{"id": 30, "nome": "Promo", "idGrupoTag": 31, "nomeGrupoTag": "Campanhas"}],
		"custos": [{"data": "2024-01-15", "precoCusto": 45.5, "precoVenda": 90.8,
			"custoMedio": 44.0, "impostosRecuperaveis": 5.0, "saldoAnterior": 20.0, "saldoAtual": 30.0}],
		"dataCriacao": "2024-01-10T12:00:00-03:00", "dataAlteracao": "2024-02-01T09:30:00-03:00"
	}`)
	mustWrite(t, mustResult(replicaingest.WriteProductDetail(ctx, database, "acc-a", fixture, now)))
	reader, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := reader.Record(ctx, "acc-a", "produtos", "5140", "full")
	if err != nil || !found {
		t.Fatalf("product 5140: found=%v err=%v", found, err)
	}
	requireDetailShape(t, "produtos", got.Fields)
	wantFields := decodeObject(t, fixture)
	delete(wantFields, "dataCriacao")
	delete(wantFields, "dataAlteracao")
	want := normalizeNumbers(wantFields)
	actual := normalizeNumbers(got.Fields)
	if !reflect.DeepEqual(actual, want) {
		wantText, _ := json.MarshalIndent(want, "", "  ")
		actualText, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("product full mismatch.\nwant: %s\ngot:  %s", wantText, actualText)
	}
}

func TestFullContactRoundTrip(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	fixture := json.RawMessage(`{
		"id": 800, "codigo": "C-800", "nome": "Ada Lovelace", "fantasia": "Ada ME",
		"cpfCnpj": "11122233344", "rg": "1234567", "inscricaoEstadual": "112233",
		"email": "ada@example.com", "celular": "11999990001", "telefone": "1133334444",
		"tipoPessoa": "F", "situacao": "B", "statusCrm": "C",
		"endereco": {"endereco": "Rua A", "numero": "100", "complemento": "Sala 1",
			"bairro": "Centro", "municipio": "Sao Paulo", "uf": "SP", "cep": "01001000", "pais": "Brasil"},
		"enderecoCobranca": {"endereco": "Rua B", "numero": "200", "complemento": "",
			"bairro": "Bela Vista", "municipio": "Sao Paulo", "uf": "SP", "cep": "01310000", "pais": "Brasil"},
		"vendedor": {"id": 50}, "inscricaoMunicipal": "445566", "emailNfe": "nfe@example.com",
		"telefoneAdicional": "1144445555", "site": "https://ada.example",
		"cpfMae": "22233344455", "cpfPai": "33344455566", "nomeMae": "Mae", "nomePai": "Pai",
		"dataNascimento": "1990-05-01", "estadoCivil": 1, "naturalidade": "Londres",
		"profissao": "Analista", "sexo": "feminino", "limiteCredito": 5000.0,
		"regimeTributario": 2, "observacoes": "obs", "observacoesDoContato": "nota",
		"dataCriacao": "2024-01-10T12:00:00-03:00", "dataAtualizacao": "2024-02-01T09:30:00-03:00",
		"contatos": [{"id": 1, "nome": "Grace", "email": "grace@example.com",
			"telefone": "1155556666", "ramal": "10", "setor": "Compras"}],
		"tipos": [{"id": 40, "descricao": "Cliente"}]
	}`)
	mustWrite(t, mustResult(replicaingest.WriteContactDetail(ctx, database, "acc-a", fixture, now)))
	reader, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := reader.Record(ctx, "acc-a", "contatos", "800", "full")
	if err != nil || !found {
		t.Fatalf("contact 800: found=%v err=%v", found, err)
	}
	requireDetailShape(t, "contatos", got.Fields)
	want := normalizeNumbers(decodeObject(t, fixture))
	actual := normalizeNumbers(got.Fields)
	if !reflect.DeepEqual(actual, want) {
		wantText, _ := json.MarshalIndent(want, "", "  ")
		actualText, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("contact full mismatch.\nwant: %s\ngot:  %s", wantText, actualText)
	}
}

func TestFullOrderRoundTrip(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	fixture := json.RawMessage(`{
		"id": 12, "numeroPedido": 7, "idNotaFiscal": 99, "dataFaturamento": "2024-02-01",
		"valorTotalProdutos": 100.0, "valorTotalPedido": 112.5, "listaPreco": {"id": 5},
		"cliente": {"id": 800},
		"enderecoEntrega": {"endereco": "Rua C", "numero": "300", "complemento": "Casa",
			"bairro": "Moema", "municipio": "Sao Paulo", "cep": "04077000", "uf": "SP",
			"pais": "Brasil", "nomeDestinatario": "Ada", "cpfCnpj": "11122233344",
			"tipoPessoa": "F", "telefone": "1166667777", "inscricaoEstadual": "778899"},
		"ecommerce": {"id": 6, "numeroPedidoEcommerce": "EC-1", "numeroPedidoCanalVenda": "CV-1"},
		"transportador": {"id": 7, "codigoRastreamento": "TR123", "urlRastreamento": "https://t.example/TR123",
			"fretePorConta": "R", "formaEnvio": {"id": 8}, "formaFrete": {"id": 9}},
		"deposito": {"id": 11}, "vendedor": {"id": 50}, "naturezaOperacao": {"id": 12},
		"intermediador": {"id": 13},
		"pagamento": {"condicaoPagamento": "30 dias", "categoria": {"id": 14},
			"formaRecebimento": {"id": 15}, "meioPagamento": {"id": 16},
			"parcelas": [{"data": "2024-03-05", "dias": 30, "valor": 112.5, "observacoes": "parcela unica",
				"formaRecebimento": {"id": 15}, "meioPagamento": {"id": 16},
				"transacao": {"idExterno": "EXT-1", "idPagamentoExterno": "PAY-1"}}]},
		"itens": [{"produto": {"id": 5140}, "quantidade": 2, "valorUnitario": 50.0, "infoAdicional": "seminovo"}],
		"pagamentosIntegrados": [{"valor": 112.5, "tipoPagamento": 1, "cnpjIntermediador": "00111222000133",
			"codigoAutorizacao": "AUTH-9", "codigoBandeira": 4}],
		"situacao": 1, "data": "2024-02-03", "dataEntrega": "2024-02-10",
		"numeroOrdemCompra": "OC-77", "valorDesconto": 5.0, "valorFrete": 12.5,
		"valorFretePagoEmpresa": 2.5, "valorOutrasDespesas": 3.0, "dataPrevista": "2024-02-09",
		"dataEnvio": "2024-02-05T10:00:00-03:00", "observacoes": "entregar tarde",
		"observacoesInternas": "cliente vip", "origemPedido": 0,
		"notaFiscal": {"numero": "123", "serie": "1", "chaveAcesso": "CHAVE",
			"dataEmissao": "2024-02-02", "valor": 112.5, "situacao": "1"},
		"marcadores": [{"descricao": "fragil"}]
	}`)
	mustWrite(t, mustResult(replicaingest.WriteOrderDetail(ctx, database, "acc-a", fixture, now)))
	reader, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := reader.Record(ctx, "acc-a", "pedidos", "12", "full")
	if err != nil || !found {
		t.Fatalf("order 12: found=%v err=%v", found, err)
	}
	requireDetailShape(t, "pedidos", got.Fields)
	want := normalizeNumbers(decodeObject(t, fixture))
	actual := normalizeNumbers(got.Fields)
	if !reflect.DeepEqual(actual, want) {
		wantText, _ := json.MarshalIndent(want, "", "  ")
		actualText, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("order full mismatch.\nwant: %s\ngot:  %s", wantText, actualText)
	}
}
