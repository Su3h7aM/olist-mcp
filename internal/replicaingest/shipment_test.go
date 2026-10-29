package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
)

func shipmentTestDB(test *testing.T) *sql.DB {
	test.Helper()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	test.Cleanup(func() {
		if err := database.Close(); err != nil {
			test.Error(err)
		}
	})
	ctx := context.Background()
	for _, query := range []string{"PRAGMA foreign_keys=ON", "CREATE TABLE accounts (id TEXT PRIMARY KEY)"} {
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
func shipmentTestCount(test *testing.T, database *sql.DB, query string) int {
	test.Helper()
	var count int
	if err := database.QueryRow(query).Scan(&count); err != nil {
		test.Fatal(err)
	}
	return count
}
func TestShipmentSeparation(test *testing.T) {
	database := shipmentTestDB(test)
	ctx := context.Background()
	now := time.Now()
	if _, err := WriteShipmentSeparationList(ctx, database, "a", json.RawMessage(`{"id":1,"situacao":"1","cliente":{"id":7}}`), now); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteShipmentSeparationDetail(ctx, database, "a", json.RawMessage(`{"id":1,"situacao":2,"volumes":"box","itens":[{"produto":{"id":8},"quantidade":2}]}`), now); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteShipmentSeparationList(ctx, database, "a", json.RawMessage(`{"id":1,"situacao":"3"}`), now); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM separations WHERE id=1 AND detail_state='detail' AND volumes='box'", "SELECT count(*) FROM separation_items WHERE separation_id=1 AND product_id=8", "SELECT count(*) FROM contacts WHERE id=7 AND is_stub=1", "SELECT count(*) FROM products WHERE id=8 AND is_stub=1"} {
		if shipmentTestCount(test, database, query) != 1 {
			test.Fatal(query)
		}
	}
	if _, err := WriteShipmentSeparationDetail(ctx, database, "a", json.RawMessage(`{"id":1,"itens":[]}`), now); err != nil {
		test.Fatal(err)
	}
	if shipmentTestCount(test, database, "SELECT count(*) FROM separation_items") != 0 {
		test.Fatal("children not replaced")
	}
	if _, err := WriteShipmentSeparationList(ctx, database, "a", json.RawMessage(`{"id":2,"situacao":99}`), now); err == nil {
		test.Fatal("invalid enum accepted")
	}
	if shipmentTestCount(test, database, "SELECT count(*) FROM separations WHERE id=2") != 0 {
		test.Fatal("invalid enum wrote row")
	}
	if _, err := database.ExecContext(ctx, "INSERT INTO separation_items(account_id,separation_id,position) VALUES('b',1,0)"); err == nil {
		test.Fatal("cross account accepted")
	}
}
func TestShipmentGroup(test *testing.T) {
	database := shipmentTestDB(test)
	ctx := context.Background()
	now := time.Now()
	if _, err := WriteShipmentGroupList(ctx, database, "a", json.RawMessage(`{"id":3,"identificacao":"group"}`), now); err != nil {
		test.Fatal(err)
	}
	result, err := WriteShipmentGroupDetail(ctx, database, "a", json.RawMessage(`{"id":3,"expedicoes":[{"id":4,"logistica":{"valorDeclarado":"bad"}}]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	if !strings.Contains(strings.Join(result.Skipped, ","), "valorDeclarado") {
		test.Fatal(result.Skipped)
	}
	if _, err = WriteShipmentGroupList(ctx, database, "a", json.RawMessage(`{"id":3}`), now); err != nil {
		test.Fatal(err)
	}
	if shipmentTestCount(test, database, "SELECT count(*) FROM shipment_items WHERE expedition_id=4 AND logistica_valor_declarado_cents IS NULL") != 1 || shipmentTestCount(test, database, "SELECT count(*) FROM shipment_groups WHERE id=3 AND detail_state='detail'") != 1 {
		test.Fatal("detail lost")
	}
	if _, err = WriteShipmentGroupDetail(ctx, database, "a", json.RawMessage(`{"id":3,"expedicoes":[]}`), now); err != nil {
		test.Fatal(err)
	}
	if shipmentTestCount(test, database, "SELECT count(*) FROM shipment_items") != 0 {
		test.Fatal("children not replaced")
	}
}
