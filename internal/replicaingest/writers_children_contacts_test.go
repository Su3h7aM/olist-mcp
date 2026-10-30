package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteContactPersons(t *testing.T) {
	db := openTestDB(t)
	raw := []json.RawMessage{json.RawMessage(`{"id":7,"nome":"Ana","telefone":"123","ramal":"4","email":"ana@example.test","setor":"Sales"}`)}
	if _, err := WriteContactPersons(context.Background(), db, "acc-a", 10, raw, testNow); err != nil {
		t.Fatal(err)
	}
	var name, phone, extension, email, sector string
	if err := db.QueryRow(`SELECT nome,telefone,ramal,email,setor FROM contact_persons WHERE account_id='acc-a' AND contact_id=10 AND person_id=7`).Scan(&name, &phone, &extension, &email, &sector); err != nil || name != "Ana" || phone != "123" || extension != "4" || email != "ana@example.test" || sector != "Sales" {
		t.Fatalf("person: %s %s %s %s %s %v", name, phone, extension, email, sector, err)
	}
}
