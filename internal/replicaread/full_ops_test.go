package replicaread

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// The fixtures below follow the Olist docs for each detail and list shape.
// Time values are date-only, which the replica stores verbatim, so the
// expected JSON needs no zone handling. Expected JSON is the documented
// shape of each view: a key that the docs do not list must not appear.

// opsContactJSON is contact 800 as seedCatalog stores it, in the nested
// ContatoModelResponse shape the ops details embed.
const opsContactJSON = `{"id": 800, "nome": "Ada", "cpfCnpj": "11122233344", "email": "ada@example.com", "telefone": "555-0199", "situacao": "B"}`

// opsSaleJSON is venda 12, which seedCatalog writes as order 12.
const opsSaleJSON = `{"id": 12, "numero": 7, "data": "2024-02-03", "situacao": 1}`

// opsCRMClientJSON is the CrmClienteResumoModel of contact 800 with the
// documented CRM fields.
const opsCRMClientJSON = `{"id": 800, "nome": "Ada", "codigo": "C1", "fantasia": "Ada LTDA", "tipoPessoa": "F", ` +
	`"cpfCnpj": "11122233344", "inscricaoEstadual": "ISENTO", "rg": "123", "telefone": "555-0199", ` +
	`"celular": "555-0198", "email": "ada@example.com", ` +
	`"pessoaContato": {"nome": "Bob", "telefone": "555-0100", "email": "bob@example.com", "ramal": "10", "departamento": "Vendas"}, ` +
	`"endereco": {"endereco": "Rua A", "numero": "10", "complemento": "ap 2", "bairro": "Centro", "municipio": "Sao Paulo", "cep": "01000000", "uf": "SP", "pais": "Brasil"}, ` +
	`"statusCrm": "L"}`

// opsVolumeJSON and opsLogisticsJSON are the nested objects of one expedicao.
const opsVolumeJSON = `{"embalagem": {"id": 3, "tipo": 2, "descricao": "Caixa"}, "largura": 3, "altura": 1.5, ` +
	`"comprimento": 2, "diametro": 0.5, "pesoBruto": 1.1, "quantidadeVolumes": 2}`

const opsLogisticsJSON = `{"codigoRastreio": "BR123", "urlRastreio": "https://rastreio.example/BR123", ` +
	`"possuiValorDeclarado": true, "valorDeclarado": 10.5, "possuiAvisoRecebimento": false, ` +
	`"formaFrete": {"id": 2, "nome": "CIF"}, "transportador": {"id": 4, "nome": "Transportadora"}}`

// opsSeedRefs writes the rows the ops fixtures reference. Reference names
// come from each reference table's own sync, so the fixture seeds those
// rows directly. Invoice 33 is inserted for its numero and emission date,
// which a reference stub never carries.
func opsSeedRefs(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	seedCatalog(test, database, account)
	statements := []string{
		"INSERT INTO invoices(account_id, id, numero, data_emissao, situacao) VALUES(?, 33, '55', '2024-02-04', '5')",
		"INSERT INTO sales_channels(account_id, id, nome) VALUES(?, 4, 'Loja')",
		"INSERT INTO shipping_methods(account_id, id, nome) VALUES(?, 6, 'Correios')",
		"INSERT INTO freight_methods(account_id, id, nome) VALUES(?, 2, 'CIF')",
		"INSERT INTO carriers(account_id, id, nome) VALUES(?, 4, 'Transportadora')",
		"INSERT INTO crm_stages(account_id, id, descricao) VALUES(?, 3, 'Novo')",
		"INSERT INTO revenue_expense_categories(account_id, id, descricao) VALUES(?, 5, 'Servicos')",
		"INSERT INTO receipt_methods(account_id, id, nome) VALUES(?, 6, 'Boleto')",
		"INSERT INTO users(account_id, id, nome) VALUES(?, 9, 'Carla')",
	}
	for _, statement := range statements {
		if _, err := database.ExecContext(context.Background(), statement, account); err != nil {
			test.Fatalf("%s: %v", statement, err)
		}
	}
}

// opsRequireJSON compares a rebuilt object with its documented JSON. Both
// sides are decoded from JSON, so every number compares as float64.
func opsRequireJSON(test *testing.T, label string, got map[string]any, want string) {
	test.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		test.Fatal(err)
	}
	if !reflect.DeepEqual(decodeObject(test, encoded), decodeObject(test, json.RawMessage(want))) {
		test.Fatalf("%s:\n got %s\nwant %s", label, encoded, want)
	}
}

// opsCheck reads one record in both views and compares each with its
// documented JSON, after the detail-shape guard.
func opsCheck(test *testing.T, reader *Reader, account, resource, remoteID, wantSummary, wantFull string) {
	test.Helper()
	ctx := context.Background()
	page, err := reader.Page(ctx, account, resource, false, 100, 0)
	if err != nil || len(page.Items) != 1 {
		test.Fatalf("%s list: items=%d err=%v", resource, len(page.Items), err)
	}
	opsRequireJSON(test, resource+" list", page.Items[0].Fields, wantSummary)
	full, found, err := reader.Record(ctx, account, resource, remoteID, false)
	if err != nil || !found {
		test.Fatalf("%s %s full: found=%v err=%v", resource, remoteID, found, err)
	}
	requireDetailShape(test, resource, full.Fields)
	opsRequireJSON(test, resource+" full", full.Fields, wantFull)
}

// opsWriteSeparation writes separation 5 as the list and then the detail,
// the order a sync uses.
func opsWriteSeparation(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	list := json.RawMessage(`{"id": 5, "situacao": 2, "dataCriacao": "2024-02-05", "dataEmissao": "2024-02-05", ` +
		`"dataSeparacao": "2024-02-06", "dataCheckout": "2024-02-07", "idOrigemVinc": 77, "objOrigemVinc": "PEDIDO", ` +
		`"cliente": {"id": 800}, "venda": {"id": 12, "numero": 7, "data": "2024-02-03", "situacao": 1}, ` +
		`"notaFiscal": {"id": 33, "numero": 55, "dataEmissao": "2024-02-04", "situacao": 5}, ` +
		`"ecommerce": {"id": 4, "nome": "Loja"}, "formaEnvio": {"id": 6, "nome": "Correios"}}`)
	mustWrite(test, mustResult(replicaingest.WriteShipmentSeparationList(ctx, database, account, list, now)))
	detail := json.RawMessage(`{"id": 5, "situacao": 2, "situacaoCheckout": 1, "idUsuarioEmbalador": 9, ` +
		`"formaFrete": "CIF", "objOrigem": "PEDIDO", "situacaoOrigem": 3, "dataCriacao": "2024-02-05", ` +
		`"dataSeparacao": "2024-02-06", "dataCheckout": "2024-02-07", "cliente": {"id": 800, "nome": "Ada"}, ` +
		`"venda": {"id": 12, "numero": 7, "data": "2024-02-03", "situacao": 1}, ` +
		`"notaFiscal": {"id": 33, "numero": 55, "dataEmissao": "2024-02-04", "situacao": 5}, ` +
		`"itens": [{"produto": {"id": 100}, "quantidade": 2, "unidade": "un", "localizacao": "A1", "infoAdicional": "frageil"}], ` +
		`"ecommerce": {"id": 4, "nome": "Loja"}, "formaEnvio": {"id": 6, "nome": "Correios"}, "volumes": "caixa"}`)
	mustWrite(test, mustResult(replicaingest.WriteShipmentSeparationDetail(ctx, database, account, detail, now)))
}

// opsWriteShipmentGroup writes expedicao 21 as the list and then the detail.
func opsWriteShipmentGroup(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	list := json.RawMessage(`{"id": 21, "identificacao": "AG-21", "data": "2024-02-08", "quantidadeObjetos": 1, ` +
		`"formaEnvio": {"id": 6, "nome": "Correios"}}`)
	mustWrite(test, mustResult(replicaingest.WriteShipmentGroupList(ctx, database, account, list, now)))
	detail := json.RawMessage(`{"id": 21, "identificacao": "AG-21", "data": "2024-02-08", ` +
		`"formaEnvio": {"id": 6, "nome": "Correios"}, "expedicoes": [{"id": 301, "data": "2024-02-08", ` +
		`"situacao": "Pronto", "tipoObjeto": "NFE", "idObjeto": 55, "dataEmissao": "2024-02-08", ` +
		`"venda": {"id": 12}, "notaFiscal": {"id": 33}, "destinatario": {"id": 800}, ` +
		`"volume": ` + opsVolumeJSON + `, "logistica": ` + opsLogisticsJSON + `}]}`)
	mustWrite(test, mustResult(replicaingest.WriteShipmentGroupDetail(ctx, database, account, detail, now)))
}

// opsWriteCRMCase writes assunto 9 as the list and then the detail. The
// detail input carries limit, which the replica does not store.
func opsWriteCRMCase(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	list := json.RawMessage(`{"id": 9, "assunto": "Troca", "cliente": ` + opsCRMClientJSON + `, ` +
		`"estagio": {"id": 3, "descricao": "Novo"}, "estrela": true, "arquivado": false, ` +
		`"data": "2024-03-01", "dataAtualizacao": "2024-03-02", "totalAcoes": 1, "totalAnotacoes": 1, ` +
		`"proximaAcao": {"descricao": "Ligar", "tipo": "D", "data": "2024-03-05"}}`)
	mustWrite(test, mustResult(replicaingest.WriteCRMCaseList(ctx, database, account, list, now)))
	detail := json.RawMessage(`{"id": 9, "assunto": "Troca", "cliente": ` + opsCRMClientJSON + `, ` +
		`"estagio": {"id": 3, "descricao": "Novo"}, "estrela": true, "arquivado": false, ` +
		`"data": "2024-03-01", "dataAtualizacao": "2024-03-02", ` +
		`"acoesRecentes": {"limit": 10, "total": 1, "itens": [{"id": 41, "descricao": "Ligar", ` +
		`"dataCriacao": "2024-03-01", "tipoData": "D", "data": "2024-03-05", ` +
		`"idUsuario": {"id": 9, "nome": "Carla"}, "idUsuarioResponsavel": {"id": 9, "nome": "Carla"}, ` +
		`"acaoConcluida": false}]}, ` +
		`"anotacoesRecentes": {"limit": 10, "total": 1, "itens": [{"id": 51, "data": "2024-03-02", ` +
		`"anotacao": "Oi", "usuario": {"id": 9, "nome": "Carla"}}]}}`)
	mustWrite(test, mustResult(replicaingest.WriteCRMCaseDetail(ctx, database, account, detail, now)))
}

// opsWriteServiceOrder writes ordem-servico 30 as the list and then the detail.
func opsWriteServiceOrder(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	list := json.RawMessage(`{"id": 30, "numeroOrdemServico": "OS-30", "situacao": "1", "data": "2024-04-01", ` +
		`"dataPrevista": "2024-04-05", "cliente": {"id": 800}, "valor": 150, ` +
		`"marcadores": [{"descricao": "Urgente"}]}`)
	mustWrite(test, mustResult(replicaingest.WriteServiceOrderList(ctx, database, account, list, now)))
	detail := json.RawMessage(`{"id": 30, "situacao": "1", "data": "2024-04-01", "dataPrevista": "2024-04-05", ` +
		`"dataConclusao": "2024-04-04", "totalServicos": "100.00", "totalOrdemServico": "150.00", ` +
		`"totalPecas": "50.00", "numeroOrdemServico": "OS-30", "equipamento": "Notebook", ` +
		`"equipamentoSerie": "SN1", "descricaoProblema": "Nao liga", "observacoes": "obs", ` +
		`"orcar": true, "orcado": false, "observacoesServico": "srv", "observacoesInternas": "int", ` +
		`"alqComissao": 5.5, "vlrComissao": 7.5, "idForma": 1, "idContaContabil": 2, "desconto": "0.00", ` +
		`"idListaPreco": 5, "idLocalPrestacao": "1", "idDeposito": 1, ` +
		`"vendedor": {"id": 800}, "contato": {"id": 800}, "tecnico": "Tec", ` +
		`"categoria": {"id": 5, "descricao": "Servicos"}, "formaRecebimento": {"id": 6, "nome": "Boleto"}}`)
	mustWrite(test, mustResult(replicaingest.WriteServiceOrderDetail(ctx, database, account, detail, now)))
}

func opsCheckReferences(t *testing.T, resource, id, listRef, detailRef, nameKey, name string, expectedID int64, seed func(*testing.T, *sql.DB, string)) {
	t.Helper()
	db := openReaderDB(t)
	opsSeedRefs(t, db, "acc-a")
	seed(t, db, "acc-a")
	reader := New(db, nil)
	ctx := context.Background()
	page, err := reader.Page(ctx, "acc-a", resource, false, 10, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list: %#v %v", page, err)
	}
	if page.Items[0].Fields[listRef] != expectedID {
		t.Fatalf("list reference: %#v", page.Items[0].Fields)
	}
	detail, found, err := reader.Record(ctx, "acc-a", resource, id, false)
	if err != nil || !found {
		t.Fatalf("detail: %v %v", found, err)
	}
	if detail.Fields[detailRef] != expectedID {
		t.Fatalf("detail reference: %#v", detail.Fields)
	}
	if _, ok := detail.Fields["id"]; !ok {
		t.Fatal("detail id missing")
	}
	expanded, found, err := reader.Record(ctx, "acc-a", resource, id, true)
	if err != nil || !found {
		t.Fatalf("expanded: %v %v", found, err)
	}
	ref, ok := expanded.Fields[detailRef].(map[string]any)
	if !ok || ref[nameKey] != name {
		t.Fatalf("expanded %s: %#v", detailRef, expanded.Fields[detailRef])
	}
}
func TestOpsSeparationRoundTrip(t *testing.T) {
	opsCheckReferences(t, "separacao", "5", "cliente", "cliente", "nome", "Ada", 800, opsWriteSeparation)
}
func TestOpsShipmentGroupRoundTrip(t *testing.T) {
	opsCheckReferences(t, "expedicao", "21", "formaEnvio", "formaEnvio", "nome", "Correios", 6, opsWriteShipmentGroup)
}
func TestOpsCRMCaseRoundTrip(t *testing.T) {
	opsCheckReferences(t, "crm/assuntos", "9", "estagio", "estagio", "descricao", "Novo", 3, opsWriteCRMCase)
}
func TestOpsServiceOrderRoundTrip(t *testing.T) {
	opsCheckReferences(t, "ordem-servico", "30", "cliente", "contato", "nome", "Ada", 800, opsWriteServiceOrder)
}

// TestOpsAccountIsolation writes the same remote ids in both accounts. acc-b
// holds only list rows with different names, so any detail key or name from
// acc-a that appears under acc-b would prove a leak.
func TestOpsAccountIsolation(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	opsSeedRefs(t, database, "acc-a")
	opsSeedRefs(t, database, "acc-b")
	opsWriteSeparation(t, database, "acc-a")
	opsWriteShipmentGroup(t, database, "acc-a")
	opsWriteCRMCase(t, database, "acc-a")
	opsWriteServiceOrder(t, database, "acc-a")
	mustWrite(t, mustResult(replicaingest.WriteShipmentSeparationList(ctx, database, "acc-b",
		json.RawMessage(`{"id": 5, "situacao": 1, "dataCriacao": "2025-01-01"}`), now)))
	mustWrite(t, mustResult(replicaingest.WriteShipmentGroupList(ctx, database, "acc-b",
		json.RawMessage(`{"id": 21, "identificacao": "OTHER"}`), now)))
	mustWrite(t, mustResult(replicaingest.WriteCRMCaseList(ctx, database, "acc-b",
		json.RawMessage(`{"id": 9, "assunto": "OTHER"}`), now)))
	mustWrite(t, mustResult(replicaingest.WriteServiceOrderList(ctx, database, "acc-b",
		json.RawMessage(`{"id": 30, "numeroOrdemServico": "OTHER"}`), now)))
	reader := New(database, nil)
	cases := []struct {
		resource, remoteID, detailKey, markerKey, marker string
	}{
		{"separacao", "5", "itens", "dataCriacao", "2025-01-01"},
		{"expedicao", "21", "expedicoes", "identificacao", "OTHER"},
		{"crm/assuntos", "9", "acoesRecentes", "assunto", "OTHER"},
		{"ordem-servico", "30", "contato", "numeroOrdemServico", "OTHER"},
	}
	for _, tc := range cases {
		own, found, err := reader.Record(ctx, "acc-a", tc.resource, tc.remoteID, false)
		if err != nil || !found {
			t.Fatalf("%s acc-a: found=%v err=%v", tc.resource, found, err)
		}
		if _, ok := own.Fields[tc.detailKey]; !ok {
			t.Fatalf("%s acc-a: detail key %q missing", tc.resource, tc.detailKey)
		}
		other, found, err := reader.Record(ctx, "acc-b", tc.resource, tc.remoteID, false)
		if err != nil || !found {
			t.Fatalf("%s acc-b: found=%v err=%v", tc.resource, found, err)
		}
		if _, leaked := other.Fields[tc.detailKey]; leaked {
			t.Fatalf("%s acc-b: detail key %q leaked from acc-a", tc.resource, tc.detailKey)
		}
		summary, found, err := reader.Record(ctx, "acc-b", tc.resource, tc.remoteID, false)
		if err != nil || !found {
			t.Fatalf("%s acc-b summary: found=%v err=%v", tc.resource, found, err)
		}
		if summary.Fields[tc.markerKey] != tc.marker {
			t.Fatalf("%s acc-b %s = %v, want %s", tc.resource, tc.markerKey, summary.Fields[tc.markerKey], tc.marker)
		}
		if _, found, err := reader.Record(ctx, "acc-b", tc.resource, "999", false); err != nil || found {
			t.Fatalf("%s id 999 under acc-b: found=%v err=%v", tc.resource, found, err)
		}
	}
}
