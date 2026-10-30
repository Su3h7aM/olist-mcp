package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteProductAttachments(t *testing.T) {
	db := openTestDB(t)
	_, err := WriteProductAttachments(context.Background(), db, "acc-a", 12, json.RawMessage(`[{"id":15,"url":"https://example.test/a","externo":true}]`), testNow)
	if err != nil {
		t.Fatal(err)
	}
	var url string
	var external int
	if err = db.QueryRow(`SELECT url,externo FROM product_attachments WHERE account_id='acc-a' AND product_id=12 AND attachment_id=15`).Scan(&url, &external); err != nil || url != "https://example.test/a" || external != 1 {
		t.Fatalf("attachment: %s %d %v", url, external, err)
	}
}
func TestWriteProductTags(t *testing.T) {
	db := openTestDB(t)
	_, err := WriteProductTags(context.Background(), db, "acc-a", 12, json.RawMessage(`{"id":12,"codigo":"SKU","nome":"Product","tags":[{"id":15,"nome":"Tag","idGrupoTag":16,"nomeGrupoTag":"Group"}]}`), testNow)
	if err != nil {
		t.Fatal(err)
	}
	var name, group string
	var id int
	if err = db.QueryRow(`SELECT tag_nome,tag_group_id,tag_group_nome FROM product_tags WHERE account_id='acc-a' AND product_id=12 AND tag_id=15`).Scan(&name, &id, &group); err != nil || name != "Tag" || id != 16 || group != "Group" {
		t.Fatalf("tag: %s %d %s %v", name, id, group, err)
	}
}
