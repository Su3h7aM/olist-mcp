package replicaread

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

type coreFetcher struct {
	calls []string
	write func(string, string) error
}

func (f *coreFetcher) FetchRecord(_ context.Context, account, resource, id string) (bool, error) {
	f.calls = append(f.calls, account+":"+resource+":"+id)
	if f.write != nil {
		return true, f.write(account, id)
	}
	return false, errors.New("unavailable")
}
func coreRegister(t *testing.T) {
	t.Helper()
	previous := projections
	projections = make(map[string]projection)
	t.Cleanup(func() { projections = previous })
	order := func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
		return map[string]any{"id": row["id"], "cliente": row["cliente_id"]}, nil
	}
	contact := func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
		return map[string]any{"id": row["id"], "nome": row["nome"]}, nil
	}
	register("pedidos", projection{list: order, detail: order, refs: []refSpec{{path: []string{"cliente"}, target: "contatos"}}})
	register("contatos", projection{list: contact, detail: contact})
}
func coreWriteContact(db *sql.DB, account, id, name string) error {
	payload := json.RawMessage(fmt.Sprintf(`{"id":%s,"nome":%q}`, id, name))
	_, err := replicaingest.WriteContactList(context.Background(), db, account, payload, time.Now())
	return err
}
func TestCoreReferenceProjectionAndIsolation(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	seedCatalog(t, db, "acc-a")
	seedCatalog(t, db, "acc-b")
	if err := coreWriteContact(db, "acc-b", "800", "Other"); err != nil {
		t.Fatal(err)
	}
	r := New(db, nil)
	ctx := context.Background()
	row, found, err := r.Record(ctx, "acc-a", "pedidos", "12", false)
	if err != nil || !found || row.Fields["cliente"] != int64(800) {
		t.Fatalf("unexpanded: %#v %v %v", row, found, err)
	}
	page, err := r.Page(ctx, "acc-a", "pedidos", true, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	ref := page.Items[0].Fields["cliente"].(map[string]any)
	if ref["nome"] != "Ada" {
		t.Fatalf("account isolation: %#v", ref)
	}
}
func TestCoreFetchAndMemoize(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	if err := coreWriteContact(db, "acc-b", "800", "Other"); err != nil {
		t.Fatal(err)
	}
	f := &coreFetcher{write: func(account, id string) error { return coreWriteContact(db, account, id, "Fetched") }}
	r := New(db, f)
	rows := []Row{{Fields: map[string]any{"cliente": int64(800)}}, {Fields: map[string]any{"cliente": int64(800)}}}
	r.projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	if len(f.calls) != 1 || f.calls[0] != "acc-a:contatos:800" {
		t.Fatalf("calls: %#v", f.calls)
	}
	for _, row := range rows {
		if row.Fields["cliente"].(map[string]any)["nome"] != "Fetched" {
			t.Fatalf("row: %#v", row)
		}
	}
}
func TestCoreFailedFetchIsUnresolved(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	f := &coreFetcher{}
	r := New(db, f)
	rows := []Row{{Fields: map[string]any{"cliente": int64(800)}}}
	r.projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	ref := rows[0].Fields["cliente"].(map[string]any)
	if ref["id"] != int64(800) || ref["resolved"] != false || len(f.calls) != 1 {
		t.Fatalf("ref=%#v calls=%v", ref, f.calls)
	}
}
func TestCoreFetchCap(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	f := &coreFetcher{}
	r := New(db, f)
	rows := make([]Row, 55)
	for i := range rows {
		rows[i] = Row{Fields: map[string]any{"cliente": int64(i + 1)}}
	}
	r.projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	if len(f.calls) != maxExpansionFetches {
		t.Fatalf("calls=%d", len(f.calls))
	}
	if rows[54].Fields["cliente"].(map[string]any)["resolved"] != false {
		t.Fatal("cap must leave unresolved")
	}
}

func TestCoreRecordFetchFailure(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	seedCatalog(t, db, "acc-a")
	if _, err := db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE orders SET cliente_id = 801 WHERE account_id = ? AND id = ?", "acc-a", 12); err != nil {
		t.Fatal(err)
	}
	f := &coreFetcher{}
	row, found, err := New(db, f).Record(context.Background(), "acc-a", "pedidos", "12", true)
	if err != nil || !found {
		t.Fatalf("record: found=%v err=%v", found, err)
	}
	ref, ok := row.Fields["cliente"].(map[string]any)
	if !ok || ref["id"] != int64(801) || ref["resolved"] != false || len(f.calls) != 1 {
		t.Fatalf("ref=%#v calls=%v", ref, f.calls)
	}
}

func TestCoreInternalReferenceIsolation(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	if _, err := db.Exec(`INSERT INTO financial_accounts(account_id,id,descricao,is_stub) VALUES ('acc-a',7,'A',0),('acc-b',7,'B',0),('acc-b',8,'Private',0),('acc-a',9,'Stub',1)`); err != nil {
		t.Fatal(err)
	}
	old, existed := projections["financial_accounts"]
	delete(projections, "financial_accounts")
	t.Cleanup(func() {
		delete(projections, "financial_accounts")
		if existed {
			projections["financial_accounts"] = old
		}
	})
	field := func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
		return map[string]any{"id": row["id"], "descricao": row["descricao"]}, nil
	}
	register("financial_accounts", projection{list: field, detail: field})
	p := projections["pedidos"]
	p.refs = []refSpec{{path: []string{"cliente"}, target: "financial_accounts"}}
	projections["pedidos"] = p
	f := &coreFetcher{}
	rows := []Row{{Fields: map[string]any{"cliente": int64(7)}}, {Fields: map[string]any{"cliente": int64(8)}}, {Fields: map[string]any{"cliente": int64(9)}}}
	New(db, f).projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	if got := rows[0].Fields["cliente"].(map[string]any)["descricao"]; got != "A" {
		t.Fatalf("resolved: %v", got)
	}
	for _, row := range rows[1:] {
		if row.Fields["cliente"].(map[string]any)["resolved"] != false {
			t.Fatalf("unexpected resolution: %#v", row)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("internal target must not fetch: %v", f.calls)
	}
}

func TestCoreUnregisteredTargetDoesNotFetch(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	p := projections["pedidos"]
	p.refs = []refSpec{{path: []string{"cliente"}, target: "financial_accounts"}}
	projections["pedidos"] = p
	old, existed := projections["financial_accounts"]
	delete(projections, "financial_accounts")
	t.Cleanup(func() {
		if existed {
			projections["financial_accounts"] = old
		}
	})
	f := &coreFetcher{}
	rows := []Row{{Fields: map[string]any{"cliente": int64(7)}}}
	New(db, f).projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	if len(f.calls) != 0 || rows[0].Fields["cliente"].(map[string]any)["resolved"] != false {
		t.Fatalf("rows=%v calls=%v", rows, f.calls)
	}
}

func TestCoreReferencePreservesSnapshot(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	if err := coreWriteContact(db, "acc-a", "800", "Target"); err != nil {
		t.Fatal(err)
	}
	p := projections["pedidos"]
	p.refs = []refSpec{{path: []string{"cliente"}, idKey: "id", target: "contatos"}}
	projections["pedidos"] = p
	contact := func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
		return map[string]any{"id": row["id"], "nome": row["nome"], "email": "target@example.com"}, nil
	}
	projections["contatos"] = projection{list: contact, detail: contact}
	rows := []Row{{Fields: map[string]any{"cliente": map[string]any{"id": int64(800), "nome": "Snapshot", "extra": "preserved"}}}, {Fields: map[string]any{"cliente": map[string]any{"id": int64(801), "nome": "Missing snapshot"}}}}
	New(db, nil).projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	got := rows[0].Fields["cliente"].(map[string]any)
	if got["nome"] != "Snapshot" || got["extra"] != "preserved" || got["id"] != int64(800) || got["email"] != "target@example.com" {
		t.Fatalf("resolved snapshot: %#v", got)
	}
	missing := rows[1].Fields["cliente"].(map[string]any)
	if missing["nome"] != "Missing snapshot" || missing["resolved"] != false {
		t.Fatalf("unresolved snapshot: %#v", missing)
	}
}

func TestCoreArrayReferenceElements(t *testing.T) {
	coreRegister(t)
	db := openReaderDB(t)
	if err := coreWriteContact(db, "acc-a", "800", "Target"); err != nil {
		t.Fatal(err)
	}
	p := projections["pedidos"]
	p.refs = []refSpec{{path: []string{"tipos"}, idKey: "id", target: "contatos"}}
	projections["pedidos"] = p
	rows := []Row{{Fields: map[string]any{"tipos": []any{map[string]any{"id": int64(800), "nome": "Snapshot"}, map[string]any{"id": int64(801), "nome": "Missing"}}}}}
	New(db, nil).projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	items := rows[0].Fields["tipos"].([]any)
	a := items[0].(map[string]any)
	b := items[1].(map[string]any)
	if a["nome"] != "Snapshot" || a["id"] != int64(800) || b["nome"] != "Missing" || b["resolved"] != false {
		t.Fatalf("items: %#v", items)
	}
	p.refs = []refSpec{{path: []string{"tipos"}, target: "contatos"}}
	projections["pedidos"] = p
	rows = []Row{{Fields: map[string]any{"tipos": []any{int64(800)}}}}
	New(db, nil).projectReferences(context.Background(), "acc-a", "pedidos", rows, true)
	if rows[0].Fields["tipos"].([]any)[0].(map[string]any)["nome"] != "Target" {
		t.Fatalf("scalar: %#v", rows)
	}
}
