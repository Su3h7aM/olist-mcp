package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func queryRegistry(t *testing.T, db *sql.DB, table, account string, id int64) map[string]any {
	t.Helper()
	cols := []string{"is_stub", "synced_at"}
	switch table {
	case "brands":
		cols = append([]string{"descricao"}, cols...)
	case "categories":
		cols = append([]string{"descricao", "caminho_completo", "parent_id", "detail_state", "list_seen_at", "detail_synced_at"}, cols...)
	case "tags":
		cols = append([]string{"nome", "grupo", "tag_group_id"}, cols...)
	case "tag_groups":
		cols = append([]string{"nome"}, cols...)
	case "sellers":
		cols = append([]string{"situacao", "contact_id"}, cols...)
	case "contact_types":
		cols = append([]string{"nome", "perfil_contato"}, cols...)
	case "deposits":
		cols = append([]string{"descricao", "padrao", "desconsidera_saldo", "possui_reserva", "tipo", "detail_state", "list_seen_at", "detail_synced_at"}, cols...)
	}
	sel := ""
	for i, c := range cols {
		if i > 0 {
			sel += ", "
		}
		sel += c
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	q := "SELECT " + sel + " FROM " + table + " WHERE account_id = ? AND id = ?"
	if err := db.QueryRowContext(context.Background(), q, account, id).Scan(ptrs...); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for i, c := range cols {
		out[c] = vals[i]
	}
	return out
}

// textVal unwraps a TEXT column the mapper stored as *string.
func textVal(v any) (string, bool) {
	s, ok := v.(*string)
	if !ok || s == nil {
		return "", false
	}
	return *s, true
}

// int64Val unwraps an INTEGER column the mapper stored as *int64.
func int64Val(v any) (int64, bool) {
	n, ok := v.(*int64)
	if !ok || n == nil {
		return 0, false
	}
	return *n, true
}

// boolVal unwraps a boolean column the mapper stored as *int.
func boolVal(v any) (int, bool) {
	n, ok := v.(*int)
	if !ok || n == nil {
		return 0, false
	}
	return *n, true
}

func TestMapBrandList(t *testing.T) {
	m, res, err := MapBrandList(json.RawMessage(`{"id": 6, "descricao": "Brand", "zzz": 1}`))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := textVal(m.Row.values["descricao"]); m.Row.ID != 6 || !ok || s != "Brand" {
		t.Fatalf("row: %+v", m.Row)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapBrandList(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		t.Fatal("brand without id must fail")
	}
}

func TestMapCategoryTree(t *testing.T) {
	raw := json.RawMessage(`{
		"id": 1, "descricao": "Root", "caminhoCompleto": "Root",
		"filhas": [
			{"id": 2, "descricao": "Child", "filhas": [{"id": 3, "descricao": "Leaf"}]},
			{"id": 4, "descricao": "Child2", "bogus": 1},
			{"descricao": "noid"}
		],
		"zzz": 2
	}`)
	tree, res, err := MapCategoryTree(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Rows) != 4 {
		t.Fatalf("flattened rows: %d", len(tree.Rows))
	}
	got := map[int64]*RegistryRow{}
	for _, r := range tree.Rows {
		got[r.ID] = r
	}
	p2, ok2 := int64Val(got[2].values["parent_id"])
	p3, ok3 := int64Val(got[3].values["parent_id"])
	if !ok2 || p2 != 1 || !ok3 || p3 != 2 {
		t.Fatalf("parent links: %v %v", got[2].values, got[3].values)
	}
	if _, ok := got[1].values["parent_id"]; ok {
		t.Fatalf("root must have no parent: %v", got[1].values)
	}
	for _, want := range []string{"zzz", "filhas.bogus", "filhas.id"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if _, _, err := MapCategoryTree(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		t.Fatal("tree without id must fail")
	}
}

func TestMapCategoryDetail(t *testing.T) {
	raw := json.RawMessage(`{
		"id": 10, "descricao": "D", "caminhoCompleto": "P > D",
		"categoriaPai": {"id": 9, "descricao": "P", "extra": 1},
		"filhas": [{"id": 11, "descricao": "Kid"}],
		"zzz": 1
	}`)
	tree, res, err := MapCategoryDetail(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Rows) != 2 || tree.Rows[0].ID != 10 || tree.Rows[1].ID != 11 {
		t.Fatalf("rows: %+v", tree.Rows)
	}
	if p, ok := int64Val(tree.Rows[0].values["parent_id"]); !ok || p != 9 {
		t.Fatalf("parent: %v", tree.Rows[0].values)
	}
	if len(tree.Stubs) != 1 || tree.Stubs[0].Table != "categories" || tree.Stubs[0].ID != 9 || tree.Stubs[0].Texts["descricao"] != "P" {
		t.Fatalf("stubs: %+v", tree.Stubs)
	}
	for _, want := range []string{"zzz", "categoriaPai.extra"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapTagList(t *testing.T) {
	raw := json.RawMessage(`{"id": 30, "nome": "Tag", "grupo": "G", "idGrupoTag": 31, "zzz": 1}`)
	m, res, err := MapTagList(raw)
	if err != nil {
		t.Fatal(err)
	}
	g, okg := int64Val(m.Row.values["tag_group_id"])
	s, oks := textVal(m.Row.values["grupo"])
	if !okg || g != 31 || !oks || s != "G" {
		t.Fatalf("row: %+v", m.Row.values)
	}
	if len(m.Stubs) != 1 || m.Stubs[0].Table != "tag_groups" || m.Stubs[0].ID != 31 {
		t.Fatalf("stubs: %+v", m.Stubs)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapTagList(json.RawMessage(`{"nome": "noid"}`)); err == nil {
		t.Fatal("tag without id must fail")
	}
}

func TestMapTagGroupList(t *testing.T) {
	m, res, err := MapTagGroupList(json.RawMessage(`{"id": 31, "nome": "Grp", "zzz": 1}`))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := textVal(m.Row.values["nome"]); !ok || s != "Grp" {
		t.Fatalf("row: %+v", m.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
}

func TestMapSellerList(t *testing.T) {
	raw := json.RawMessage(`{"id": 50, "situacao": "A", "contato": {"id": 500, "nome": "Sam"}, "zzz": 1}`)
	m, res, err := MapSellerList(raw)
	if err != nil {
		t.Fatal(err)
	}
	sit, oks := textVal(m.Row.values["situacao"])
	cid, okc := int64Val(m.Row.values["contact_id"])
	if !oks || sit != "A" || !okc || cid != 500 {
		t.Fatalf("row: %+v", m.Row.values)
	}
	if len(m.Stubs) != 1 || m.Stubs[0].Table != "contacts" || m.Stubs[0].ID != 500 || m.Stubs[0].Texts["nome"] != "Sam" {
		t.Fatalf("stubs: %+v", m.Stubs)
	}
	// contato.nome fills the stub but has no seller column, mirroring
	// vendedor.nome on the contact side.
	for _, want := range []string{"zzz", "contato.nome"} {
		if !has(res.Skipped, want) {
			t.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if _, _, err := MapSellerList(json.RawMessage(`{"id": 51, "situacao": "Z"}`)); err == nil {
		t.Fatal("situacao Z must be rejected")
	}
	if _, _, err := MapSellerList(json.RawMessage(`{"situacao": "A"}`)); err == nil {
		t.Fatal("seller without id must fail")
	}
}

func TestMapContactTypeList(t *testing.T) {
	m, res, err := MapContactTypeList(json.RawMessage(`{"id": 3, "nome": "Cliente", "perfilContato": 1, "zzz": 1}`))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := int64Val(m.Row.values["perfil_contato"]); !ok || p != 1 {
		t.Fatalf("row: %+v", m.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	// The swagger declares perfilContato as a string holding integer
	// codes; a numeric string must map the same way.
	m2, _, err := MapContactTypeList(json.RawMessage(`{"id": 4, "perfilContato": "2"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := int64Val(m2.Row.values["perfil_contato"]); !ok || p != 2 {
		t.Fatalf("string code: %+v", m2.Row.values)
	}
	for _, body := range []string{`{"id": 5, "perfilContato": 9}`, `{"id": 5, "perfilContato": "9"}`} {
		if _, _, err := MapContactTypeList(json.RawMessage(body)); err == nil {
			t.Fatalf("perfilContato outside 0-5 must be rejected: %s", body)
		}
	}
}

func TestMapDepositList(t *testing.T) {
	raw := json.RawMessage(`{"id": 7, "descricao": "Main", "padrao": true, "desconsideraSaldo": false, "possuiReserva": true, "tipo": "P", "zzz": 1}`)
	m, res, err := MapDepositList(raw)
	if err != nil {
		t.Fatal(err)
	}
	desc, okd := textVal(m.Row.values["descricao"])
	tipo, okt := textVal(m.Row.values["tipo"])
	if !okd || desc != "Main" || !okt || tipo != "P" {
		t.Fatalf("row: %+v", m.Row.values)
	}
	pad, okp := boolVal(m.Row.values["padrao"])
	des, okdes := boolVal(m.Row.values["desconsidera_saldo"])
	resv, okrv := boolVal(m.Row.values["possui_reserva"])
	if !okp || pad != 1 || !okdes || des != 0 || !okrv || resv != 1 {
		t.Fatalf("booleans: %+v", m.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		t.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapDepositDetail(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		t.Fatal("deposit without id must fail")
	}
}

func TestRegistryRealRowReplacesStub(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	// Seed one stub per table through the existing referencing writers.
	stock := json.RawMessage(`{"idProduto": 600, "sku": "S600", "nome": "W", "depositos": [{"id": 77, "nome": "Main"}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", stock, testNow); err != nil {
		t.Fatal(err)
	}
	prodDetail := json.RawMessage(`{
		"id": 601, "descricao": "P",
		"categoria": {"id": 55, "nome": "Cat", "caminhoCompleto": "All > Cat"},
		"marca": {"id": 61, "nome": "Brand"},
		"fornecedores": [{"id": 700, "nome": "Sup"}],
		"tags": [{"id": 72, "nome": "Tag", "idGrupoTag": 71, "nomeGrupoTag": "Grp"}]
	}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", prodDetail, testNow); err != nil {
		t.Fatal(err)
	}
	contactDetail := json.RawMessage(`{
		"id": 800, "nome": "C", "vendedor": {"id": 51},
		"tipos": [{"id": 41, "descricao": "Cliente"}]
	}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", contactDetail, testNow); err != nil {
		t.Fatal(err)
	}

	stubCases := []struct {
		table string
		id    int64
	}{
		{"deposits", 77}, {"categories", 55}, {"brands", 61},
		{"tags", 72}, {"tag_groups", 71}, {"sellers", 51}, {"contact_types", 41},
	}
	for _, c := range stubCases {
		if got := queryRegistry(t, db, c.table, "acc-a", c.id); got["is_stub"] != int64(1) {
			t.Fatalf("%s/%d should start as stub: %v", c.table, c.id, got)
		}
	}

	writes := []struct {
		table string
		id    int64
		fn    func() (Result, error)
	}{
		{"brands", 61, func() (Result, error) {
			return WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "Real Brand"}`), testNow2)
		}},
		{"categories", 55, func() (Result, error) {
			return WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "Real Cat"}`), testNow2)
		}},
		{"tags", 72, func() (Result, error) {
			return WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "Real Tag", "grupo": "G", "idGrupoTag": 71}`), testNow2)
		}},
		{"tag_groups", 71, func() (Result, error) {
			return WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "Real Grp"}`), testNow2)
		}},
		{"sellers", 51, func() (Result, error) {
			return WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "A", "contato": {"id": 700}}`), testNow2)
		}},
		{"contact_types", 41, func() (Result, error) {
			return WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "Cliente", "perfilContato": 1}`), testNow2)
		}},
		{"deposits", 77, func() (Result, error) {
			return WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "Real Dep", "padrao": true, "desconsideraSaldo": false, "possuiReserva": true, "tipo": "P"}`), testNow2)
		}},
	}
	for _, w := range writes {
		if _, err := w.fn(); err != nil {
			t.Fatal(err)
		}
		got := queryRegistry(t, db, w.table, "acc-a", w.id)
		if got["is_stub"] != int64(0) {
			t.Fatalf("%s/%d should be real: %v", w.table, w.id, got)
		}
		if got["synced_at"] != "2026-09-16T12:00:00Z" {
			t.Fatalf("%s/%d synced_at: %v", w.table, w.id, got)
		}
	}
	if got := queryRegistry(t, db, "brands", "acc-a", 61); got["descricao"] != "Real Brand" {
		t.Fatalf("brand: %v", got)
	}
	// The category tree write carries no caminho_completo, so the stub
	// fill from the product detail must survive it.
	if got := queryRegistry(t, db, "categories", "acc-a", 55); got["descricao"] != "Real Cat" || got["caminho_completo"] != "All > Cat" {
		t.Fatalf("category: %v", got)
	}
	if got := queryRegistry(t, db, "categories", "acc-a", 55); got["list_seen_at"] != "2026-09-16T12:00:00Z" || got["detail_state"] != "list" {
		t.Fatalf("category list state: %v", got)
	}
	if got := queryRegistry(t, db, "deposits", "acc-a", 77); got["padrao"] != int64(1) || got["tipo"] != "P" || got["detail_state"] != "list" {
		t.Fatalf("deposit: %v", got)
	}
	if got := queryRegistry(t, db, "tags", "acc-a", 72); got["nome"] != "Real Tag" || got["tag_group_id"] != int64(71) {
		t.Fatalf("tag: %v", got)
	}
	if got := queryRegistry(t, db, "sellers", "acc-a", 51); got["situacao"] != "A" || got["contact_id"] != int64(700) {
		t.Fatalf("seller: %v", got)
	}
	if got := queryRegistry(t, db, "contact_types", "acc-a", 41); got["perfil_contato"] != int64(1) {
		t.Fatalf("contact type: %v", got)
	}
	fkClean(t, db)
}

func TestRegistryRealRowNotDowngraded(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "Real"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "Real"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "Real", "idGrupoTag": 71}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "Real"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "A"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "Real", "perfilContato": 2}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "Real"}`), testNow); err != nil {
		t.Fatal(err)
	}
	// Referencing writers try to stub the same ids with other names; none
	// may overwrite the real rows.
	prodDetail := json.RawMessage(`{
		"id": 601, "descricao": "P",
		"categoria": {"id": 55, "nome": "Other", "caminhoCompleto": "Other"},
		"marca": {"id": 61, "nome": "Other"},
		"tags": [{"id": 72, "nome": "Other", "idGrupoTag": 71, "nomeGrupoTag": "Other"}]
	}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", prodDetail, testNow2); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 800, "nome": "C", "vendedor": {"id": 51}, "tipos": [{"id": 41, "descricao": "Other"}]}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteStock(ctx, db, "acc-a", json.RawMessage(`{"idProduto": 600, "depositos": [{"id": 77, "nome": "Other"}]}`), testNow2); err != nil {
		t.Fatal(err)
	}
	noDowngrade := []struct {
		table string
		id    int64
		col   string
		want  string
	}{
		{"brands", 61, "descricao", "Real"},
		{"categories", 55, "descricao", "Real"},
		{"tags", 72, "nome", "Real"},
		{"tag_groups", 71, "nome", "Real"},
		{"sellers", 51, "situacao", "A"},
		{"contact_types", 41, "nome", "Real"},
		{"deposits", 77, "descricao", "Real"},
	}
	for _, c := range noDowngrade {
		got := queryRegistry(t, db, c.table, "acc-a", c.id)
		if got["is_stub"] != int64(0) || got[c.col] != c.want {
			t.Fatalf("%s/%d downgraded: %v", c.table, c.id, got)
		}
	}
	fkClean(t, db)
}

func TestRegistryCrossAccountIsolation(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "B"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "C"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "G"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "T", "idGrupoTag": 71}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "B"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "CT"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D"}`), testNow); err != nil {
		t.Fatal(err)
	}
	// A raw row in acc-b pointing at an acc-a-only registry id is
	// rejected by the composite foreign key in every case.
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id, marca_id) VALUES('acc-b', 9001, 61)"); err == nil {
		t.Fatal("cross-account brand reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id, categoria_id) VALUES('acc-b', 9002, 55)"); err == nil {
		t.Fatal("cross-account category reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO tags(account_id, id, tag_group_id) VALUES('acc-b', 7001, 71)"); err == nil {
		t.Fatal("cross-account tag group reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES('acc-b', 9003)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO product_tags(account_id, product_id, tag_id) VALUES('acc-b', 9003, 72)"); err == nil {
		t.Fatal("cross-account tag reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-b', 8001, 51)"); err == nil {
		t.Fatal("cross-account seller reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 8002)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contact_type_links(account_id, contact_id, type_id) VALUES('acc-b', 8002, 41)"); err == nil {
		t.Fatal("cross-account contact type reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES('acc-b', 9004)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO stock_balance(account_id, product_id, deposit_id, saldo, snapshot_at) VALUES('acc-b', 9004, 77, 1, 'x')"); err == nil {
		t.Fatal("cross-account deposit reference should have been rejected")
	}
	// A same-account reference is fine: the acc-b stub proves the write
	// path isolates by account.
	if _, err := WriteContactDetail(ctx, db, "acc-b", json.RawMessage(`{"id": 801, "nome": "C", "vendedor": {"id": 51}}`), testNow); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "sellers", "acc-b", 51); got["is_stub"] != int64(1) {
		t.Fatalf("same-account seller stub: %v", got)
	}
	fkClean(t, db)
}

func TestRegistryInvalidEnumRejected(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 52, "situacao": "Z"}`), testNow); err == nil {
		t.Fatal("invalid seller enum must fail")
	}
	if n := count(t, db, "SELECT count(*) FROM sellers WHERE account_id = 'acc-a' AND id = 52"); n != 0 {
		t.Fatalf("rejected seller write must store nothing: %d", n)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 42, "nome": "X", "perfilContato": 9}`), testNow); err == nil {
		t.Fatal("invalid perfilContato must fail")
	}
	if n := count(t, db, "SELECT count(*) FROM contact_types WHERE account_id = 'acc-a' AND id = 42"); n != 0 {
		t.Fatalf("rejected contact type write must store nothing: %d", n)
	}
	fkClean(t, db)
}

func TestRegistryDetailState(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	// Deposits: list, then detail, then list again.
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "deposits", "acc-a", 77); got["detail_state"] != "list" || got["list_seen_at"] != "2026-09-15T12:00:00Z" {
		t.Fatalf("deposit list state: %v", got)
	}
	if _, err := WriteDepositDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D2", "tipo": "P"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "deposits", "acc-a", 77); got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T12:00:00Z" || got["descricao"] != "D2" {
		t.Fatalf("deposit detail state: %v", got)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D3"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "deposits", "acc-a", 77); got["detail_state"] != "detail" || got["descricao"] != "D3" || got["tipo"] != "P" {
		t.Fatalf("deposit list after detail: %v", got)
	}
	// Categories: tree, then detail, then tree again.
	tree := json.RawMessage(`{"id": 1, "descricao": "Root", "filhas": [{"id": 2, "descricao": "Kid"}]}`)
	if _, err := WriteCategoryTree(ctx, db, "acc-a", tree, testNow); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT count(*) FROM categories WHERE account_id = 'acc-a'"); n != 2 {
		t.Fatalf("tree rows: %d", n)
	}
	var parent sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT parent_id FROM categories WHERE account_id = 'acc-a' AND id = 2").Scan(&parent); err != nil || !parent.Valid || parent.Int64 != 1 {
		t.Fatalf("child parent: %v %v", parent, err)
	}
	detail := json.RawMessage(`{"id": 2, "descricao": "Kid2", "categoriaPai": {"id": 1, "descricao": "Root"}}`)
	if _, err := WriteCategoryDetail(ctx, db, "acc-a", detail, testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "categories", "acc-a", 2); got["detail_state"] != "detail" || got["descricao"] != "Kid2" {
		t.Fatalf("category detail state: %v", got)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 2, "descricao": "Kid3"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "categories", "acc-a", 2); got["detail_state"] != "detail" || got["descricao"] != "Kid3" {
		t.Fatalf("category list after detail: %v", got)
	}
	// A detail naming an unknown parent stubs the parent.
	if _, err := WriteCategoryDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 20, "descricao": "N", "categoriaPai": {"id": 19, "descricao": "P"}}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "categories", "acc-a", 19); got["is_stub"] != int64(1) || got["descricao"] != "P" {
		t.Fatalf("parent stub: %v", got)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 19, "descricao": "Real P"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "categories", "acc-a", 19); got["is_stub"] != int64(0) || got["descricao"] != "Real P" {
		t.Fatalf("parent stub replaced: %v", got)
	}
	var pid int64
	if err := db.QueryRowContext(ctx, "SELECT parent_id FROM categories WHERE account_id = 'acc-a' AND id = 20").Scan(&pid); err != nil || pid != 19 {
		t.Fatalf("child link after parent replace: %v %v", pid, err)
	}
	fkClean(t, db)
}

func TestRegistryTagGroupStub(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	// A tag naming an unknown group stubs the group in the same account.
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "T", "idGrupoTag": 71}`), testNow); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "tag_groups", "acc-a", 71); got["is_stub"] != int64(1) {
		t.Fatalf("group stub: %v", got)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "G"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	if got := queryRegistry(t, db, "tag_groups", "acc-a", 71); got["is_stub"] != int64(0) || got["nome"] != "G" {
		t.Fatalf("group stub replaced: %v", got)
	}
	fkClean(t, db)
}
