package replicasync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestContactPersonsCleanupOnlyAfterCompleteListing(t *testing.T) {
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("offset") == "0" {
			fmt.Fprint(w, `{"itens":[{"id":7,"nome":"New"}],"paginacao":{"total":1}}`)
			return
		}
		if fail {
			http.Error(w, "error", 500)
			return
		}
		fmt.Fprint(w, `{"itens":[],"paginacao":{"total":1}}`)
	}))
	defer srv.Close()
	db := engineOpenTestDB(t)
	for _, q := range []string{`INSERT INTO accounts(id) VALUES('other')`, `INSERT INTO contacts(account_id,id) VALUES('acc-test',5),('other',5),('acc-test',6)`, `INSERT INTO contact_persons(account_id,contact_id,person_id) VALUES('acc-test',5,8),('other',5,8),('acc-test',6,8)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	engine := engineTestEngine(t, db, srv)
	ep := childrenEndpoint(t, "contact_persons")
	ep.Filter = url.Values{"limit": []string{"1"}}
	if err := engine.RunChildPass(context.Background(), ep, []int64{5}); err == nil {
		t.Fatal("expected page failure")
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM contact_persons WHERE person_id=8`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("failure removed rows: %d %v", count, err)
	}
	fail = false
	if err := engine.RunChildPass(context.Background(), ep, []int64{5}); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM contact_persons WHERE person_id=8`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("cleanup crossed scope: %d %v", count, err)
	}
}
