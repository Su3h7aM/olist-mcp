package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func queryRegistry(test *testing.T, db *sql.DB, table, account string, id int64) map[string]any {
	test.Helper()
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
	for position, column := range cols {
		if position > 0 {
			sel += ", "
		}
		sel += column
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for valuePosition := range vals {
		ptrs[valuePosition] = &vals[valuePosition]
	}
	query := "SELECT " + sel + " FROM " + table + " WHERE account_id = ? AND id = ?"
	if err := db.QueryRowContext(context.Background(), query, account, id).Scan(ptrs...); err != nil {
		test.Fatal(err)
	}
	out := map[string]any{}
	for resultPosition, resultColumn := range cols {
		out[resultColumn] = vals[resultPosition]
	}
	return out
}

// textVal unwraps a TEXT column the mapper stored as *string.
func textVal(value any) (string, bool) {
	text, ok := value.(*string)
	if !ok || text == nil {
		return "", false
	}
	return *text, true
}

// int64Val unwraps an INTEGER column the mapper stored as *int64.
func int64Val(value any) (int64, bool) {
	stored, ok := value.(*int64)
	if !ok || stored == nil {
		return 0, false
	}
	return *stored, true
}

// boolVal unwraps a boolean column the mapper stored as *int.
func boolVal(value any) (int, bool) {
	stored, ok := value.(*int)
	if !ok || stored == nil {
		return 0, false
	}
	return *stored, true
}

func TestMapBrandList(test *testing.T) {
	mapped, res, err := MapBrandList(json.RawMessage(`{"id": 6, "descricao": "Brand", "zzz": 1}`))
	if err != nil {
		test.Fatal(err)
	}
	if description, ok := textVal(mapped.Row.values["descricao"]); mapped.Row.ID != 6 || !ok || description != "Brand" {
		test.Fatalf("row: %+v", mapped.Row)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapBrandList(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		test.Fatal("brand without id must fail")
	}
}

func TestMapCategoryTree(test *testing.T) {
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
		test.Fatal(err)
	}
	if len(tree.Rows) != 4 {
		test.Fatalf("flattened rows: %d", len(tree.Rows))
	}
	got := map[int64]*RegistryRow{}
	for _, row := range tree.Rows {
		got[row.ID] = row
	}
	parentID, parentValid := int64Val(got[2].values["parent_id"])
	childParentID, childParentValid := int64Val(got[3].values["parent_id"])
	if !parentValid || parentID != 1 || !childParentValid || childParentID != 2 {
		test.Fatalf("parent links: %v %v", got[2].values, got[3].values)
	}
	if _, ok := got[1].values["parent_id"]; ok {
		test.Fatalf("root must have no parent: %v", got[1].values)
	}
	for _, want := range []string{"zzz", "filhas.bogus", "filhas.id"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if _, _, err := MapCategoryTree(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		test.Fatal("tree without id must fail")
	}
}

func TestMapCategoryDetail(test *testing.T) {
	raw := json.RawMessage(`{
		"id": 10, "descricao": "D", "caminhoCompleto": "P > D",
		"categoriaPai": {"id": 9, "descricao": "P", "extra": 1},
		"filhas": [{"id": 11, "descricao": "Kid"}],
		"zzz": 1
	}`)
	tree, res, err := MapCategoryDetail(raw)
	if err != nil {
		test.Fatal(err)
	}
	if len(tree.Rows) != 2 || tree.Rows[0].ID != 10 || tree.Rows[1].ID != 11 {
		test.Fatalf("rows: %+v", tree.Rows)
	}
	if parentID, ok := int64Val(tree.Rows[0].values["parent_id"]); !ok || parentID != 9 {
		test.Fatalf("parent: %v", tree.Rows[0].values)
	}
	if len(tree.Stubs) != 1 || tree.Stubs[0].Table != "categories" || tree.Stubs[0].ID != 9 || tree.Stubs[0].Texts["descricao"] != "P" {
		test.Fatalf("stubs: %+v", tree.Stubs)
	}
	for _, want := range []string{"zzz", "categoriaPai.extra"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
}

func TestMapTagList(test *testing.T) {
	raw := json.RawMessage(`{"id": 30, "nome": "Tag", "grupo": "G", "idGrupoTag": 31, "zzz": 1}`)
	mapped, res, err := MapTagList(raw)
	if err != nil {
		test.Fatal(err)
	}
	groupID, groupValid := int64Val(mapped.Row.values["tag_group_id"])
	groupLabel, groupLabelValid := textVal(mapped.Row.values["grupo"])
	if !groupValid || groupID != 31 || !groupLabelValid || groupLabel != "G" {
		test.Fatalf("row: %+v", mapped.Row.values)
	}
	if len(mapped.Stubs) != 1 || mapped.Stubs[0].Table != "tag_groups" || mapped.Stubs[0].ID != 31 {
		test.Fatalf("stubs: %+v", mapped.Stubs)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapTagList(json.RawMessage(`{"nome": "noid"}`)); err == nil {
		test.Fatal("tag without id must fail")
	}
}

func TestMapTagGroupList(test *testing.T) {
	mapped, res, err := MapTagGroupList(json.RawMessage(`{"id": 31, "nome": "Grp", "zzz": 1}`))
	if err != nil {
		test.Fatal(err)
	}
	if description, ok := textVal(mapped.Row.values["nome"]); !ok || description != "Grp" {
		test.Fatalf("row: %+v", mapped.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
}

func TestMapSellerList(test *testing.T) {
	raw := json.RawMessage(`{"id": 50, "situacao": "A", "contato": {"id": 500, "nome": "Sam"}, "zzz": 1}`)
	mapped, res, err := MapSellerList(raw)
	if err != nil {
		test.Fatal(err)
	}
	situation, situationValid := textVal(mapped.Row.values["situacao"])
	contactID, contactValid := int64Val(mapped.Row.values["contact_id"])
	if !situationValid || situation != "A" || !contactValid || contactID != 500 {
		test.Fatalf("row: %+v", mapped.Row.values)
	}
	if len(mapped.Stubs) != 1 || mapped.Stubs[0].Table != "contacts" || mapped.Stubs[0].ID != 500 || mapped.Stubs[0].Texts["nome"] != "Sam" {
		test.Fatalf("stubs: %+v", mapped.Stubs)
	}
	// contato.nome fills the stub but has no seller column, mirroring
	// vendedor.nome on the contact side.
	for _, want := range []string{"zzz", "contato.nome"} {
		if !has(res.Skipped, want) {
			test.Fatalf("skipped missing %q: %v", want, res.Skipped)
		}
	}
	if _, _, err := MapSellerList(json.RawMessage(`{"id": 51, "situacao": "Z"}`)); err == nil {
		test.Fatal("situacao Z must be rejected")
	}
	if _, _, err := MapSellerList(json.RawMessage(`{"situacao": "A"}`)); err == nil {
		test.Fatal("seller without id must fail")
	}
}

func TestMapContactTypeList(test *testing.T) {
	mapped, res, err := MapContactTypeList(json.RawMessage(`{"id": 3, "nome": "Cliente", "perfilContato": 1, "zzz": 1}`))
	if err != nil {
		test.Fatal(err)
	}
	if profileCode, ok := int64Val(mapped.Row.values["perfil_contato"]); !ok || profileCode != 1 {
		test.Fatalf("row: %+v", mapped.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	// The swagger declares perfilContato as a string holding integer
	// codes; a numeric string must map the same way.
	stringCodeMapped, _, err := MapContactTypeList(json.RawMessage(`{"id": 4, "perfilContato": "2"}`))
	if err != nil {
		test.Fatal(err)
	}
	if profileCode, ok := int64Val(stringCodeMapped.Row.values["perfil_contato"]); !ok || profileCode != 2 {
		test.Fatalf("string code: %+v", stringCodeMapped.Row.values)
	}
	for _, body := range []string{`{"id": 5, "perfilContato": 9}`, `{"id": 5, "perfilContato": "9"}`} {
		if _, _, err := MapContactTypeList(json.RawMessage(body)); err == nil {
			test.Fatalf("perfilContato outside 0-5 must be rejected: %s", body)
		}
	}
}

func TestMapDepositList(test *testing.T) {
	raw := json.RawMessage(`{"id": 7, "descricao": "Main", "padrao": true, "desconsideraSaldo": false, "possuiReserva": true, "tipo": "P", "zzz": 1}`)
	mapped, res, err := MapDepositList(raw)
	if err != nil {
		test.Fatal(err)
	}
	description, descriptionValid := textVal(mapped.Row.values["descricao"])
	depositType, depositTypeValid := textVal(mapped.Row.values["tipo"])
	if !descriptionValid || description != "Main" || !depositTypeValid || depositType != "P" {
		test.Fatalf("row: %+v", mapped.Row.values)
	}
	standard, standardValid := boolVal(mapped.Row.values["padrao"])
	ignoreBalance, ignoreBalanceValid := boolVal(mapped.Row.values["desconsidera_saldo"])
	hasReservation, reservationValid := boolVal(mapped.Row.values["possui_reserva"])
	if !standardValid || standard != 1 || !ignoreBalanceValid || ignoreBalance != 0 || !reservationValid || hasReservation != 1 {
		test.Fatalf("booleans: %+v", mapped.Row.values)
	}
	if !has(res.Skipped, "zzz") {
		test.Fatalf("unknown field not reported: %v", res.Skipped)
	}
	if _, _, err := MapDepositDetail(json.RawMessage(`{"descricao": "noid"}`)); err == nil {
		test.Fatal("deposit without id must fail")
	}
}

func TestRegistryRealRowReplacesStub(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)

	// Seed one stub per table through the existing referencing writers.
	stock := json.RawMessage(`{"idProduto": 600, "sku": "S600", "nome": "W", "depositos": [{"id": 77, "nome": "Main"}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", stock, testNow); err != nil {
		test.Fatal(err)
	}
	prodDetail := json.RawMessage(`{
		"id": 601, "descricao": "P",
		"categoria": {"id": 55, "nome": "Cat", "caminhoCompleto": "All > Cat"},
		"marca": {"id": 61, "nome": "Brand"},
		"fornecedores": [{"id": 700, "nome": "Sup"}],
		"tags": [{"id": 72, "nome": "Tag", "idGrupoTag": 71, "nomeGrupoTag": "Grp"}]
	}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", prodDetail, testNow); err != nil {
		test.Fatal(err)
	}
	contactDetail := json.RawMessage(`{
		"id": 800, "nome": "C", "vendedor": {"id": 51},
		"tipos": [{"id": 41, "descricao": "Cliente"}]
	}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", contactDetail, testNow); err != nil {
		test.Fatal(err)
	}

	stubCases := []struct {
		table string
		id    int64
	}{
		{"deposits", 77}, {"categories", 55}, {"brands", 61},
		{"tags", 72}, {"tag_groups", 71}, {"sellers", 51}, {"contact_types", 41},
	}
	for _, stubCase := range stubCases {
		if got := queryRegistry(test, db, stubCase.table, "acc-a", stubCase.id); got["is_stub"] != int64(1) {
			test.Fatalf("%s/%d should start as stub: %v", stubCase.table, stubCase.id, got)
		}
	}

	writes := []struct {
		table string
		id    int64
		fn    func() (Result, error)
	}{
		{"brands", 61, func() (Result, error) {
			return WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "Real Brand"}`), testNextDayNow)
		}},
		{"categories", 55, func() (Result, error) {
			return WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "Real Cat"}`), testNextDayNow)
		}},
		{"tags", 72, func() (Result, error) {
			return WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "Real Tag", "grupo": "G", "idGrupoTag": 71}`), testNextDayNow)
		}},
		{"tag_groups", 71, func() (Result, error) {
			return WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "Real Grp"}`), testNextDayNow)
		}},
		{"sellers", 51, func() (Result, error) {
			return WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "A", "contato": {"id": 700}}`), testNextDayNow)
		}},
		{"contact_types", 41, func() (Result, error) {
			return WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "Cliente", "perfilContato": 1}`), testNextDayNow)
		}},
		{"deposits", 77, func() (Result, error) {
			return WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "Real Dep", "padrao": true, "desconsideraSaldo": false, "possuiReserva": true, "tipo": "P"}`), testNextDayNow)
		}},
	}
	for _, writeCase := range writes {
		if _, err := writeCase.fn(); err != nil {
			test.Fatal(err)
		}
		got := queryRegistry(test, db, writeCase.table, "acc-a", writeCase.id)
		if got["is_stub"] != int64(0) {
			test.Fatalf("%s/%d should be real: %v", writeCase.table, writeCase.id, got)
		}
		if got["synced_at"] != "2026-09-16T09:00:00-03:00" {
			test.Fatalf("%s/%d synced_at: %v", writeCase.table, writeCase.id, got)
		}
	}
	if got := queryRegistry(test, db, "brands", "acc-a", 61); got["descricao"] != "Real Brand" {
		test.Fatalf("brand: %v", got)
	}
	// The category tree write carries no caminho_completo, so the stub
	// fill from the product detail must survive it.
	if got := queryRegistry(test, db, "categories", "acc-a", 55); got["descricao"] != "Real Cat" || got["caminho_completo"] != "All > Cat" {
		test.Fatalf("category: %v", got)
	}
	if got := queryRegistry(test, db, "categories", "acc-a", 55); got["list_seen_at"] != "2026-09-16T09:00:00-03:00" || got["detail_state"] != "list" {
		test.Fatalf("category list state: %v", got)
	}
	if got := queryRegistry(test, db, "deposits", "acc-a", 77); got["padrao"] != int64(1) || got["tipo"] != "P" || got["detail_state"] != "list" {
		test.Fatalf("deposit: %v", got)
	}
	if got := queryRegistry(test, db, "tags", "acc-a", 72); got["nome"] != "Real Tag" || got["tag_group_id"] != int64(71) {
		test.Fatalf("tag: %v", got)
	}
	if got := queryRegistry(test, db, "sellers", "acc-a", 51); got["situacao"] != "A" || got["contact_id"] != int64(700) {
		test.Fatalf("seller: %v", got)
	}
	if got := queryRegistry(test, db, "contact_types", "acc-a", 41); got["perfil_contato"] != int64(1) {
		test.Fatalf("contact type: %v", got)
	}
	fkClean(test, db)
}

func TestRegistryRealRowNotDowngraded(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "Real"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "Real"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "Real", "idGrupoTag": 71}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "Real"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "A"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "Real", "perfilContato": 2}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "Real"}`), testNow); err != nil {
		test.Fatal(err)
	}
	// Referencing writers try to stub the same ids with other names; none
	// may overwrite the real rows.
	prodDetail := json.RawMessage(`{
		"id": 601, "descricao": "P",
		"categoria": {"id": 55, "nome": "Other", "caminhoCompleto": "Other"},
		"marca": {"id": 61, "nome": "Other"},
		"tags": [{"id": 72, "nome": "Other", "idGrupoTag": 71, "nomeGrupoTag": "Other"}]
	}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", prodDetail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 800, "nome": "C", "vendedor": {"id": 51}, "tipos": [{"id": 41, "descricao": "Other"}]}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteStock(ctx, db, "acc-a", json.RawMessage(`{"idProduto": 600, "depositos": [{"id": 77, "nome": "Other"}]}`), testNextDayNow); err != nil {
		test.Fatal(err)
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
	for _, check := range noDowngrade {
		got := queryRegistry(test, db, check.table, "acc-a", check.id)
		if got["is_stub"] != int64(0) || got[check.col] != check.want {
			test.Fatalf("%s/%d downgraded: %v", check.table, check.id, got)
		}
	}
	fkClean(test, db)
}

func TestRegistryCrossAccountIsolation(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := WriteBrandList(ctx, db, "acc-a", json.RawMessage(`{"id": 61, "descricao": "B"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 55, "descricao": "C"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "G"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "T", "idGrupoTag": 71}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 51, "situacao": "B"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 41, "nome": "CT"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D"}`), testNow); err != nil {
		test.Fatal(err)
	}
	// A raw row in acc-b pointing at an acc-a-only registry id is
	// rejected by the composite foreign key in every case.
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id, marca_id) VALUES('acc-b', 9001, 61)"); err == nil {
		test.Fatal("cross-account brand reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id, categoria_id) VALUES('acc-b', 9002, 55)"); err == nil {
		test.Fatal("cross-account category reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO tags(account_id, id, tag_group_id) VALUES('acc-b', 7001, 71)"); err == nil {
		test.Fatal("cross-account tag group reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES('acc-b', 9003)"); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO product_tags(account_id, product_id, tag_id) VALUES('acc-b', 9003, 72)"); err == nil {
		test.Fatal("cross-account tag reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-b', 8001, 51)"); err == nil {
		test.Fatal("cross-account seller reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 8002)"); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contact_type_links(account_id, contact_id, type_id) VALUES('acc-b', 8002, 41)"); err == nil {
		test.Fatal("cross-account contact type reference should have been rejected")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES('acc-b', 9004)"); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO stock_balance(account_id, product_id, deposit_id, saldo, snapshot_at) VALUES('acc-b', 9004, 77, 1, 'x')"); err == nil {
		test.Fatal("cross-account deposit reference should have been rejected")
	}
	// A same-account reference is fine: the acc-b stub proves the write
	// path isolates by account.
	if _, err := WriteContactDetail(ctx, db, "acc-b", json.RawMessage(`{"id": 801, "nome": "C", "vendedor": {"id": 51}}`), testNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "sellers", "acc-b", 51); got["is_stub"] != int64(1) {
		test.Fatalf("same-account seller stub: %v", got)
	}
	fkClean(test, db)
}

func TestRegistryInvalidEnumRejected(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := WriteSellerList(ctx, db, "acc-a", json.RawMessage(`{"id": 52, "situacao": "Z"}`), testNow); err == nil {
		test.Fatal("invalid seller enum must fail")
	}
	if sellerCount := count(test, db, "SELECT count(*) FROM sellers WHERE account_id = 'acc-a' AND id = 52"); sellerCount != 0 {
		test.Fatalf("rejected seller write must store nothing: %d", sellerCount)
	}
	if _, err := WriteContactTypeList(ctx, db, "acc-a", json.RawMessage(`{"id": 42, "nome": "X", "perfilContato": 9}`), testNow); err == nil {
		test.Fatal("invalid perfilContato must fail")
	}
	if contactTypeCount := count(test, db, "SELECT count(*) FROM contact_types WHERE account_id = 'acc-a' AND id = 42"); contactTypeCount != 0 {
		test.Fatalf("rejected contact type write must store nothing: %d", contactTypeCount)
	}
	fkClean(test, db)
}

func TestRegistryDetailState(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	// Deposits: list, then detail, then list again.
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "deposits", "acc-a", 77); got["detail_state"] != "list" || got["list_seen_at"] != "2026-09-15T09:00:00-03:00" {
		test.Fatalf("deposit list state: %v", got)
	}
	if _, err := WriteDepositDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D2", "tipo": "P"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "deposits", "acc-a", 77); got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T09:00:00-03:00" || got["descricao"] != "D2" {
		test.Fatalf("deposit detail state: %v", got)
	}
	if _, err := WriteDepositList(ctx, db, "acc-a", json.RawMessage(`{"id": 77, "descricao": "D3"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "deposits", "acc-a", 77); got["detail_state"] != "detail" || got["descricao"] != "D3" || got["tipo"] != "P" {
		test.Fatalf("deposit list after detail: %v", got)
	}
	// Categories: tree, then detail, then tree again.
	tree := json.RawMessage(`{"id": 1, "descricao": "Root", "filhas": [{"id": 2, "descricao": "Kid"}]}`)
	if _, err := WriteCategoryTree(ctx, db, "acc-a", tree, testNow); err != nil {
		test.Fatal(err)
	}
	if categoryCount := count(test, db, "SELECT count(*) FROM categories WHERE account_id = 'acc-a'"); categoryCount != 2 {
		test.Fatalf("tree rows: %d", categoryCount)
	}
	var parent sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT parent_id FROM categories WHERE account_id = 'acc-a' AND id = 2").Scan(&parent); err != nil || !parent.Valid || parent.Int64 != 1 {
		test.Fatalf("child parent: %v %v", parent, err)
	}
	detail := json.RawMessage(`{"id": 2, "descricao": "Kid2", "categoriaPai": {"id": 1, "descricao": "Root"}}`)
	if _, err := WriteCategoryDetail(ctx, db, "acc-a", detail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "categories", "acc-a", 2); got["detail_state"] != "detail" || got["descricao"] != "Kid2" {
		test.Fatalf("category detail state: %v", got)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 2, "descricao": "Kid3"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "categories", "acc-a", 2); got["detail_state"] != "detail" || got["descricao"] != "Kid3" {
		test.Fatalf("category list after detail: %v", got)
	}
	// A detail naming an unknown parent stubs the parent.
	if _, err := WriteCategoryDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 20, "descricao": "N", "categoriaPai": {"id": 19, "descricao": "P"}}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "categories", "acc-a", 19); got["is_stub"] != int64(1) || got["descricao"] != "P" {
		test.Fatalf("parent stub: %v", got)
	}
	if _, err := WriteCategoryTree(ctx, db, "acc-a", json.RawMessage(`{"id": 19, "descricao": "Real P"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "categories", "acc-a", 19); got["is_stub"] != int64(0) || got["descricao"] != "Real P" {
		test.Fatalf("parent stub replaced: %v", got)
	}
	var parentID int64
	if err := db.QueryRowContext(ctx, "SELECT parent_id FROM categories WHERE account_id = 'acc-a' AND id = 20").Scan(&parentID); err != nil || parentID != 19 {
		test.Fatalf("child link after parent replace: %v %v", parentID, err)
	}
	fkClean(test, db)
}

func TestRegistryTagGroupStub(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	// A tag naming an unknown group stubs the group in the same account.
	if _, err := WriteTagList(ctx, db, "acc-a", json.RawMessage(`{"id": 72, "nome": "T", "idGrupoTag": 71}`), testNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "tag_groups", "acc-a", 71); got["is_stub"] != int64(1) {
		test.Fatalf("group stub: %v", got)
	}
	if _, err := WriteTagGroupList(ctx, db, "acc-a", json.RawMessage(`{"id": 71, "nome": "G"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if got := queryRegistry(test, db, "tag_groups", "acc-a", 71); got["is_stub"] != int64(0) || got["nome"] != "G" {
		test.Fatalf("group stub replaced: %v", got)
	}
	fkClean(test, db)
}
