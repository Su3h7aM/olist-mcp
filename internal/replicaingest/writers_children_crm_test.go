package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteCRMActionChildDetail(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(`INSERT INTO crm_cases(account_id,id) VALUES('acc-a',5)`); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"id":7,"idAssunto":5,"idContato":9,"descricao":"Call","idUsuario":{"id":10,"nome":"User"},"acaoConcluida":true}`)
	if _, err := WriteCRMActionChildDetail(context.Background(), db, "acc-a", 5, 7, body, testNow); err != nil {
		t.Fatal(err)
	}
	var contact, stub int
	var description string
	if err := db.QueryRow(`SELECT contact_id,descricao FROM crm_actions WHERE account_id='acc-a' AND case_id=5 AND action_id=7`).Scan(&contact, &description); err != nil || contact != 9 || description != "Call" {
		t.Fatalf("action: %d %s %v", contact, description, err)
	}
	if err := db.QueryRow(`SELECT is_stub FROM contacts WHERE account_id='acc-a' AND id=9`).Scan(&stub); err != nil || stub != 1 {
		t.Fatalf("contact stub: %d %v", stub, err)
	}
}
