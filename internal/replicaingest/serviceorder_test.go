package replicaingest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	_ "modernc.org/sqlite"
)

func serviceOrderTestDB(test *testing.T) *sql.DB {
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	test.Cleanup(func() {
		if closeErr := database.Close(); closeErr != nil {
			test.Error(closeErr)
		}
	})
	for _, query := range []string{"PRAGMA foreign_keys=ON", "CREATE TABLE accounts(id TEXT PRIMARY KEY)"} {
		if _, err = database.ExecContext(ctx, query); err != nil {
			test.Fatal(err)
		}
	}
	if err = replica.Apply(ctx, database); err != nil {
		test.Fatal(err)
	}
	if _, err = database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('a'),('b')"); err != nil {
		test.Fatal(err)
	}
	return database
}

func serviceOrderTestCount(test *testing.T, database *sql.DB, query string, args ...any) int {
	test.Helper()
	var count int
	if err := database.QueryRowContext(context.Background(), query, args...).Scan(&count); err != nil {
		test.Fatalf("%s: %v", query, err)
	}
	return count
}

func serviceOrderTestHas(skipped []string, name string) bool {
	for _, item := range skipped {
		if item == name {
			return true
		}
	}
	return false
}

func serviceOrderTestSeed(test *testing.T, database *sql.DB) (replicaingest.Result, replicaingest.Result) {
	test.Helper()
	ctx := context.Background()
	now := time.Now()
	list := json.RawMessage(`{"id":10,"numeroOrdemServico":"OS-10","data":"2024-01-02","dataPrevista":"2024-01-05 00:00:00","situacao":"0","cliente":{"id":55,"nome":"Ana"},"valor":12.5,"marcadores":[]}`)
	listRes, err := replicaingest.WriteServiceOrderList(ctx, database, "a", list, now)
	if err != nil {
		test.Fatal(err)
	}
	detail := json.RawMessage(`{"id":10,"numeroOrdemServico":"OS-10","situacao":"1","data":"2024-01-02","dataPrevista":"2024-01-05 00:00:00","dataConclusao":"2024-01-09","desconto":"5.00","totalOrdemServico":"100.00","totalPecas":"40.00","totalServicos":"60.00","alqComissao":1.5,"vlrComissao":12.5,"tecnico":"Carlos","orcado":true,"orcar":false,"equipamento":"Notebook","equipamentoSerie":"SN1","descricaoProblema":"Tela","observacoes":"obs","observacoesInternas":"int","observacoesServico":"srv","idForma":2,"idContaContabil":8,"idLocalPrestacao":"1","idDeposito":3,"idListaPreco":4,"contato":{"id":55,"nome":"Ana"},"vendedor":{"id":66,"nome":"Bia"},"categoria":{"id":77,"descricao":"Servicos"},"formaRecebimento":{"id":9,"nome":"Boleto"}}`)
	detailRes, err := replicaingest.WriteServiceOrderDetail(ctx, database, "a", detail, now)
	if err != nil {
		test.Fatal(err)
	}
	markers := []json.RawMessage{json.RawMessage(`{"descricao":"urgente"}`), json.RawMessage(`{"descricao":"garantia"}`)}
	if _, err = replicaingest.WriteServiceOrderMarkers(ctx, database, "a", 10, markers); err != nil {
		test.Fatal(err)
	}
	return listRes, detailRes
}

func TestServiceOrderListThenDetail(test *testing.T) {
	database := serviceOrderTestDB(test)
	listRes, detailRes := serviceOrderTestSeed(test, database)
	if !serviceOrderTestHas(listRes.Skipped, "valor") || !serviceOrderTestHas(listRes.Skipped, "marcadores") {
		test.Fatalf("list skipped: %v", listRes.Skipped)
	}
	if len(detailRes.Skipped) != 0 {
		test.Fatalf("detail skipped fields: %v", detailRes.Skipped)
	}
	fields := `SELECT count(*) FROM service_orders WHERE account_id='a' AND id=10 AND numero_ordem_servico='OS-10' AND detail_state='detail' AND detail_synced_at IS NOT NULL AND list_seen_at IS NOT NULL AND situacao='1' AND tecnico='Carlos' AND desconto='5.00' AND total_ordem_servico='100.00' AND total_pecas='40.00' AND total_servicos='60.00' AND vlr_comissao_cents=1250 AND alq_comissao=1.5 AND orcado=1 AND orcar=0 AND contato_id=55 AND vendedor_id=66 AND forma_recebimento_id=9 AND deposito_id=3 AND lista_preco_id=4 AND id_forma=2 AND categoria_id=77 AND data_prevista IS NOT NULL AND data_conclusao IS NOT NULL`
	if count := serviceOrderTestCount(test, database, fields); count != 1 {
		test.Fatalf("service order fields: count %d", count)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_order_markers WHERE account_id='a' AND order_id=10"); count != 2 {
		test.Fatalf("markers: count %d", count)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_order_markers WHERE account_id='a' AND order_id=10 AND position=0 AND descricao='urgente'"); count != 1 {
		test.Fatalf("marker position: count %d", count)
	}
	for _, query := range []string{
		"SELECT count(*) FROM contacts WHERE account_id='a' AND id=55 AND is_stub=1 AND nome='Ana'",
		"SELECT count(*) FROM contacts WHERE account_id='a' AND id=66 AND is_stub=1 AND nome='Bia'",
		"SELECT count(*) FROM receipt_methods WHERE account_id='a' AND id=9 AND is_stub=1 AND nome='Boleto'",
		"SELECT count(*) FROM deposits WHERE account_id='a' AND id=3 AND is_stub=1",
		"SELECT count(*) FROM price_lists WHERE account_id='a' AND id=4 AND is_stub=1",
		"SELECT count(*) FROM revenue_expense_categories WHERE account_id='a' AND id=77 AND is_stub=1",
	} {
		if count := serviceOrderTestCount(test, database, query); count != 1 {
			test.Fatalf("%s: count %d", query, count)
		}
	}
}

func TestServiceOrderListKeepsDetail(test *testing.T) {
	database := serviceOrderTestDB(test)
	serviceOrderTestSeed(test, database)
	ctx := context.Background()
	list := json.RawMessage(`{"id":10,"numeroOrdemServico":"OS-10","situacao":"3","cliente":{"id":55,"nome":"Ana"}}`)
	if _, err := replicaingest.WriteServiceOrderList(ctx, database, "a", list, time.Now()); err != nil {
		test.Fatal(err)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_orders WHERE account_id='a' AND id=10 AND detail_state='detail' AND situacao='3' AND tecnico='Carlos' AND vlr_comissao_cents=1250"); count != 1 {
		test.Fatalf("list overwrote detail state or fields: count %d", count)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_order_markers WHERE account_id='a' AND order_id=10"); count != 2 {
		test.Fatalf("list touched markers: count %d", count)
	}
}

func TestServiceOrderCrossAccount(test *testing.T) {
	database := serviceOrderTestDB(test)
	serviceOrderTestSeed(test, database)
	ctx := context.Background()
	markers := []json.RawMessage{json.RawMessage(`{"descricao":"intruso"}`)}
	if _, err := replicaingest.WriteServiceOrderMarkers(ctx, database, "b", 10, markers); err == nil {
		test.Fatal("markers for another account's order accepted")
	}
	if _, err := replicaingest.WriteServiceOrderMarkers(ctx, database, "", 10, markers); err == nil {
		test.Fatal("empty account accepted")
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_order_markers WHERE account_id='b'"); count != 0 {
		test.Fatalf("cross-account markers written: count %d", count)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_order_markers WHERE account_id='a' AND order_id=10"); count != 2 {
		test.Fatalf("owner markers changed: count %d", count)
	}
	if _, err := replicaingest.WriteServiceOrderList(ctx, database, "b", json.RawMessage(`{"id":10,"situacao":"0"}`), time.Now()); err != nil {
		test.Fatal(err)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_orders WHERE account_id='b' AND id=10 AND detail_state='list'"); count != 1 {
		test.Fatalf("account b row not isolated: count %d", count)
	}
}

func TestServiceOrderInvalidEnum(test *testing.T) {
	database := serviceOrderTestDB(test)
	ctx := context.Background()
	if _, err := replicaingest.WriteServiceOrderDetail(ctx, database, "a", json.RawMessage(`{"id":900,"situacao":"9","contato":{"id":66,"nome":"Bia"}}`), time.Now()); err == nil {
		test.Fatal("invalid detail situacao accepted")
	}
	if _, err := replicaingest.WriteServiceOrderList(ctx, database, "a", json.RawMessage(`{"id":901,"situacao":"8"}`), time.Now()); err == nil {
		test.Fatal("invalid list situacao accepted")
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_orders WHERE id IN (900, 901)"); count != 0 {
		test.Fatalf("rejected order written: count %d", count)
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM contacts WHERE account_id='a' AND id=66"); count != 0 {
		test.Fatalf("parent stub written for rejected order: count %d", count)
	}
}

func TestServiceOrderBadMoney(test *testing.T) {
	database := serviceOrderTestDB(test)
	ctx := context.Background()
	for _, raw := range []string{`{"id":902,"vlrComissao":"abc"}`, `{"id":903,"vlrComissao":-3}`, `{"id":904}`} {
		result, err := replicaingest.WriteServiceOrderDetail(ctx, database, "a", json.RawMessage(raw), time.Now())
		if err != nil {
			test.Fatal(err)
		}
		if !serviceOrderTestHas(result.Skipped, "vlrComissao") {
			test.Fatalf("%s: money not counted: %v", raw, result.Skipped)
		}
	}
	if count := serviceOrderTestCount(test, database, "SELECT count(*) FROM service_orders WHERE account_id='a' AND id IN (902, 903, 904) AND vlr_comissao_cents IS NULL"); count != 3 {
		test.Fatalf("bad money not NULL: count %d", count)
	}
}
