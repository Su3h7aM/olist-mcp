//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// observe reserves a revision and runs one writer in its own transaction, the
// way the sync runs it.
func observe(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx, revision int64) error) int64 {
	t.Helper()
	ctx := t.Context()
	revision, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return apply(ctx, tx, revision) }); err != nil {
		t.Fatal(err)
	}
	return revision
}

// storeDetail returns the detail store of a registered resource.
func storeDetail(t *testing.T, resource string) func(context.Context, replica.Tx, string, int64, int64, []byte) error {
	t.Helper()
	spec, ok := replica.ResourceByName(resource)
	if !ok || spec.Detail.Store == nil {
		t.Fatalf("%s has no detail store", resource)
	}
	return spec.Detail.Store
}

// A reference that the response carries as 0 clears the stored foreign key, and a
// response that omits the key keeps it (0109 review).
func TestServiceOrderReferencePresence(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.ServiceOrders.Name)
	// The references that the detail always carries, so that only the price list
	// and the deposit change between the observations.
	base := `"id":42,"contato":{"id":7,"nome":"Customer"},"vendedor":{"id":8,"nome":"Seller"},` +
		`"categoria":{"id":5,"descricao":"Category"},"formaRecebimento":{"id":6,"nome":"Method"}`
	write := func(references string) {
		t.Helper()
		body := []byte(`{` + base + references + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 42, revision, body)
		})
	}
	state := func() (priceList, deposit bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT price_list_id IS NOT NULL,deposit_id IS NOT NULL
 FROM replica.service_orders WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&priceList, &deposit); err != nil {
			t.Fatal(err)
		}
		return priceList, deposit
	}

	write(`,"idListaPreco":9,"idDeposito":10`)
	if priceList, deposit := state(); !priceList || !deposit {
		t.Fatalf("references were not stored: price list %t, deposit %t", priceList, deposit)
	}
	// 0 is an explicit unset reference (live: 0097).
	write(`,"idListaPreco":0,"idDeposito":0`)
	if priceList, deposit := state(); priceList || deposit {
		t.Fatalf("a 0 reference kept the foreign key: price list %t, deposit %t", priceList, deposit)
	}
	write(`,"idListaPreco":9,"idDeposito":10`)
	// An absent key is no observation: the stored reference stays.
	write(``)
	if priceList, deposit := state(); !priceList || !deposit {
		t.Fatalf("an absent reference cleared the foreign key: price list %t, deposit %t", priceList, deposit)
	}
	// An explicit null is an unset reference too.
	write(`,"idListaPreco":null,"idDeposito":null`)
	if priceList, deposit := state(); priceList || deposit {
		t.Fatalf("a null reference kept the foreign key: price list %t, deposit %t", priceList, deposit)
	}
}

// The order invoice is a record or a bare ID, and an explicit 0 clears it while an
// absent key keeps it (0109 review).
func TestOrderInvoiceReferencePresence(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	write := func(invoice string) {
		t.Helper()
		body := []byte(`{"id":42,"numeroPedido":11` + invoice + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, revision, body)
		})
	}
	state := func() bool {
		t.Helper()
		var stored bool
		if err := pool.QueryRow(ctx, `SELECT invoice_id IS NOT NULL FROM replica.orders
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		return stored
	}

	write(`,"notaFiscal":{"id":77,"numero":"1"}`)
	if !state() {
		t.Fatal("the invoice reference was not stored")
	}
	write(`,"idNotaFiscal":0`)
	if state() {
		t.Fatal("a 0 invoice reference kept the foreign key")
	}
	write(`,"idNotaFiscal":77`)
	if !state() {
		t.Fatal("the bare invoice ID was not stored")
	}
	// A record that writes its identity as text keeps the link: the shared decoder
	// normalizes the id (0109 review).
	write(`,"idNotaFiscal":0`)
	write(`,"notaFiscal":{"id":"77","numero":"1"}`)
	if !state() {
		t.Fatal("a text identity of a record lost the link")
	}
	write(``)
	if !state() {
		t.Fatal("an absent invoice reference cleared the foreign key")
	}
}

// A receipt page that does not prove that it holds the whole collection stores its
// rows and never reconciles, so two such pages cannot tombstone valid receipts
// (0109 review).
func TestReceiptPartialPageDoesNotReconcile(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.ReceivableReceipts.Name)
	parent := observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.receivables (account_id,olist_id,raw,revision)
 VALUES ($1,500,'{}'::jsonb,$2)`, firstReplicaAccount, revision)
		return err
	})
	write := func(body string) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 500, revision, []byte(body))
		})
	}
	stored := func() (live, missed int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE deleted_at IS NULL),COALESCE(max(missed_scans),0)
 FROM replica.receivable_receipts WHERE account_id=$1`, firstReplicaAccount).Scan(&live, &missed); err != nil {
			t.Fatal(err)
		}
		return live, missed
	}

	write(`[{"id":100,"idConta":"500"},{"id":101,"idConta":"500"}]`)
	if live, _ := stored(); live != 2 {
		t.Fatalf("complete collection stored %d receipts, want 2", live)
	}
	if parent == 0 {
		t.Fatal("no parent revision")
	}
	// Live can answer one receipt with a page that names neither a complete total
	// nor the first offset. Two of them would retire receipt 101.
	partial := `{"itens":[{"id":100,"idConta":"500"}],"paginacao":{"limit":1,"offset":1,"total":null}}`
	write(partial)
	write(partial)
	write(partial)
	if live, missed := stored(); live != 2 || missed != 0 {
		t.Fatalf("a partial page reconciled the collection: %d live, %d missed", live, missed)
	}
	// A page that proves the whole collection does reconcile.
	write(`{"itens":[{"id":100,"idConta":"500"}],"paginacao":{"limit":1,"offset":0,"total":1}}`)
	write(`{"itens":[{"id":100,"idConta":"500"}],"paginacao":{"limit":1,"offset":0,"total":1}}`)
	if live, _ := stored(); live != 1 {
		t.Fatalf("a proven page did not retire the missing receipt: %d live", live)
	}
}

// A reference that a product writer omits keeps the stored link; a present 0 or
// null clears it (0109 review).
func TestProductReferencePresence(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.Products.Name)
	write := func(tag, line string) {
		t.Helper()
		body := []byte(`{"id":800,"descricao":"Kit","sku":"K","situacao":"A","tipo":"K","tags":[` + tag +
			`],"producao":{"produtos":[` + line + `],"etapas":["cut"]}}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 800, revision, body)
		})
	}
	state := func() (tagGroup, component bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT tag.tag_group_id IS NOT NULL FROM replica.product_tags t
  JOIN replica.tags tag ON (tag.account_id,tag.id)=(t.account_id,t.tag_id)
  JOIN replica.products p ON p.account_id=t.account_id AND p.id=t.product_id
  WHERE t.account_id=$1 AND p.olist_id=800 AND t.deleted_at IS NULL ORDER BY t.ordinal LIMIT 1),
 (SELECT product_id IS NOT NULL FROM replica.product_manufacturing m
  JOIN replica.products p ON p.account_id=m.account_id AND p.id=m.parent_product_id
  WHERE m.account_id=$1 AND p.olist_id=800 AND m.deleted_at IS NULL ORDER BY m.ordinal LIMIT 1)`,
			firstReplicaAccount).Scan(&tagGroup, &component); err != nil {
			t.Fatal(err)
		}
		return tagGroup, component
	}

	write(`{"id":11,"nome":"Tag","idGrupoTag":3,"nomeGrupoTag":"Group"}`,
		`{"produto":{"id":802,"sku":"C"},"quantidade":1}`)
	if tagGroup, component := state(); !tagGroup || !component {
		t.Fatalf("references were not stored: tag group %t, component %t", tagGroup, component)
	}
	// An omitted reference key is no observation.
	write(`{"id":11,"nome":"Tag"}`, `{"quantidade":1}`)
	if tagGroup, component := state(); !tagGroup || !component {
		t.Fatalf("an absent reference cleared the link: tag group %t, component %t", tagGroup, component)
	}
	// A present 0 clears it.
	write(`{"id":11,"nome":"Tag","idGrupoTag":0}`, `{"produto":0,"quantidade":1}`)
	if tagGroup, component := state(); tagGroup || component {
		t.Fatalf("a 0 reference kept the link: tag group %t, component %t", tagGroup, component)
	}
}

// A null receipt collection is no observation: it proves nothing, so two such
// pages cannot tombstone the receipts that the replica holds (0109 review).
func TestNullReceiptCollectionDoesNotReconcile(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.ReceivableReceipts.Name)
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.receivables (account_id,olist_id,raw,revision)
 VALUES ($1,500,'{}'::jsonb,$2)`, firstReplicaAccount, revision)
		return err
	})
	write := func(body string) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 500, revision, []byte(body))
		})
	}
	write(`[{"id":100,"idConta":"500"},{"id":101,"idConta":"500"}]`)
	// Two pages that carry a null collection and a pagination that would otherwise
	// prove an empty one.
	write(`{"itens":null,"paginacao":{"offset":0,"total":0}}`)
	write(`{"itens":null,"paginacao":{"offset":0,"total":0}}`)
	var live, missed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE deleted_at IS NULL),COALESCE(max(missed_scans),0)
 FROM replica.receivable_receipts WHERE account_id=$1`, firstReplicaAccount).Scan(&live, &missed); err != nil {
		t.Fatal(err)
	}
	if live != 2 || missed != 0 {
		t.Fatalf("a null collection reconciled: %d live, %d missed", live, missed)
	}
}

// An omitted component keeps the kit row and its position; a present 0 clears the
// link by writing no row, so the position retires at once (0109 review).
func TestKitLineWithoutComponentRetires(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.Products.Name)
	write := func(kit string) {
		t.Helper()
		body := []byte(`{"id":800,"descricao":"Kit","sku":"K","situacao":"A","tipo":"K","kit":` + kit + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 800, revision, body)
		})
	}
	stored := func() (live, deleted int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE k.deleted_at IS NULL),count(*) FILTER (WHERE k.deleted_at IS NOT NULL)
 FROM replica.product_kit_items k JOIN replica.products p ON p.account_id=k.account_id AND p.id=k.parent_product_id
 WHERE k.account_id=$1 AND p.olist_id=800`, firstReplicaAccount).Scan(&live, &deleted); err != nil {
			t.Fatal(err)
		}
		return live, deleted
	}

	write(`[{"produto":{"id":802,"sku":"C"},"quantidade":1}]`)
	if live, _ := stored(); live != 1 {
		t.Fatalf("kit stored %d rows, want 1", live)
	}
	// An omitted component is no observation of the key: the row keeps its product,
	// stores the other fields and resets its miss count. A miss before it, and
	// another omit after it, do not retire the row.
	if _, err := pool.Exec(ctx, `UPDATE replica.product_kit_items SET missed_scans=1 WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	write(`[{"quantidade":2}]`)
	var kept bool
	var missed int
	var quantity string
	if err := pool.QueryRow(ctx, `SELECT k.product_id IS NOT NULL,k.missed_scans,k.quantity::text
 FROM replica.product_kit_items k
 JOIN replica.products p ON p.account_id=k.account_id AND p.id=k.parent_product_id
 WHERE k.account_id=$1 AND p.olist_id=800`, firstReplicaAccount).Scan(&kept, &missed, &quantity); err != nil {
		t.Fatal(err)
	}
	if live, _ := stored(); live != 1 || !kept || missed != 0 || quantity != "2" {
		t.Fatalf("an absent component kept the old row: %d live, component %t, missed %d, quantity %s", live, kept, missed, quantity)
	}
	// A second omit, without a component observation in between, keeps the row.
	write(`[{"quantidade":2}]`)
	if live, _ := stored(); live != 1 {
		t.Fatalf("a repeated omit retired the row: %d live", live)
	}
	// 0 names no component: the position writes no row, and the old one retires
	// with this detail.
	write(`[{"produto":0}]`)
	if live, deleted := stored(); live != 0 || deleted != 1 {
		t.Fatalf("the old component did not retire: %d live, %d deleted", live, deleted)
	}
	// An omitted component must not revive the tombstoned row.
	write(`[{"quantidade":1}]`)
	if live, _ := stored(); live != 0 {
		t.Fatalf("an omitted component revived a tombstoned row: %d live", live)
	}
}

// A marker body that is null is no observation; an empty array clears the markers
// and an undocumented key stays in raw (0109 review).
func TestMarkerObservation(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	markers := func(body []byte) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return replica.StoreMarkers(ctx, tx, firstReplicaAccount, 42, revision, body)
		})
	}
	state := func() string {
		t.Helper()
		var stored *string
		if err := pool.QueryRow(ctx, `SELECT CASE WHEN p.markers_present THEN COALESCE((SELECT jsonb_agg(m.raw ORDER BY m.ordinal)
 FROM replica.order_markers m WHERE (m.account_id,m.order_id)=(p.account_id,p.id)
 AND m.revision=p.markers_revision AND m.deleted_at IS NULL),'[]')::text END FROM replica.orders p
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored == nil {
			return "null"
		}
		return *stored
	}

	markers([]byte(`[{"descricao":"A","cor":"red"}]`))
	if got := state(); !strings.Contains(got, "descricao") || !strings.Contains(got, "cor") {
		t.Fatalf("markers with an undocumented key = %s", got)
	}
	markers([]byte(`null`))
	if got := state(); got == "null" {
		t.Fatal("a null markers body replaced the stored markers")
	}
	// A detail without a marker array keeps them too.
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, revision, []byte(`{"id":42,"numeroPedido":11,"marcadores":null}`))
	})
	if got := state(); got == "null" {
		t.Fatal("a null markers field of a detail replaced the stored markers")
	}
	markers([]byte(`[]`))
	if got := state(); got != "[]" {
		t.Fatalf("an empty marker array did not clear the markers: %s", got)
	}
}

// The marker revision of a detail that carries no marker array does not fence the
// marker read that the sync reserved first (0109 review).
func TestOrderMarkersAcceptAnEarlierRevision(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	reserve := func() int64 {
		t.Helper()
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	// The sync reserves the marker read before the detail read, and can store the
	// detail first.
	markerRevision, detailRevision := reserve(), reserve()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, detailRevision,
			[]byte(`{"id":42,"numeroPedido":11,"marcadores":null}`))
	}); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return replica.StoreMarkers(ctx, tx, firstReplicaAccount, 42, markerRevision, []byte(`[{"descricao":"Reviewed"}]`))
	}); err != nil {
		t.Fatal(err)
	}
	var stored *string
	if err := pool.QueryRow(ctx, `SELECT CASE WHEN p.markers_present THEN COALESCE((SELECT jsonb_agg(m.raw ORDER BY m.ordinal)
 FROM replica.order_markers m WHERE (m.account_id,m.order_id)=(p.account_id,p.id)
 AND m.revision=p.markers_revision AND m.deleted_at IS NULL),'[]')::text END FROM replica.orders p
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == nil || !strings.Contains(*stored, "Reviewed") {
		t.Fatalf("a detail without markers fenced an earlier marker read: %v", stored)
	}
}

// An embedded collection that arrives as one object is stored by the writer, not
// only by the shared helper (0109 rule 4, review).
func TestEmbeddedCollectionAsOneObject(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	contact := storeDetail(t, replica.Contacts.Name)
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return contact(ctx, tx, firstReplicaAccount, 7, revision,
			[]byte(`{"id":7,"nome":"Customer","contatos":{"id":71,"nome":"Person","email":"p@example.invalid"}}`))
	})
	var people int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.contact_people WHERE account_id=$1`, firstReplicaAccount).Scan(&people); err != nil {
		t.Fatal(err)
	}
	if people != 1 {
		t.Fatalf("one contact object stored %d people, want 1", people)
	}

	invoice := storeDetail(t, "invoices")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return invoice(ctx, tx, firstReplicaAccount, 60, revision,
			[]byte(`{"id":60,"itens":{"idItem":1,"idProduto":3,"quantidade":1,"valorUnitario":"2,5"}}`))
	})
	var items int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.invoice_items WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&items); err != nil {
		t.Fatal(err)
	}
	if items != 1 {
		t.Fatalf("one invoice item object stored %d items, want 1", items)
	}
}

// A child that a page of another parent lists moves to that parent: the upsert
// sets the parent column, because the replica cannot prove that Olist forbids a
// child to appear under another parent (coordinator decision, 0109 review).
func TestChildPageMovesTheRowToItsParent(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision)
 VALUES ($1,1,'{}',$2),($1,2,'{}',$2)`, firstReplicaAccount, revision)
		return err
	})
	spec, ok := replica.ResourceByName("crm_actions")
	if !ok || spec.StoreParentPage == nil {
		t.Fatal("crm actions have no parent page store")
	}
	store := func(parent int64) {
		t.Helper()
		page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":2,"descricao":"Call"}`)}}
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return spec.StoreParentPage(ctx, tx, firstReplicaAccount, parent, revision, page, true)
		})
	}
	ownParent := func() int64 {
		t.Helper()
		var subject int64
		if err := pool.QueryRow(ctx, `SELECT s.olist_id FROM replica.crm_actions a
 JOIN replica.crm_subjects s ON s.account_id=a.account_id AND s.id=a.crm_subject_id
 WHERE a.account_id=$1 AND a.olist_id=2`, firstReplicaAccount).Scan(&subject); err != nil {
			t.Fatal(err)
		}
		return subject
	}
	store(2)
	if subject := ownParent(); subject != 2 {
		t.Fatalf("the action belongs to subject %d, want 2", subject)
	}
	store(1)
	if subject := ownParent(); subject != 1 {
		t.Fatalf("the moved action belongs to subject %d, want 1", subject)
	}
}

// A detail that carries a null or absent collection must not delete the stored
// rows; an empty array is an observation that clears them (0109 review).
func TestOrderItemsNullKeepsStoredItems(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	write := func(items string) {
		t.Helper()
		body := []byte(`{"id":42,"numeroPedido":11,"itens":` + items + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, revision, body)
		})
	}
	items := func() int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.order_items i
 JOIN replica.orders o ON o.account_id=i.account_id AND o.id=i.order_id
 WHERE i.account_id=$1 AND o.olist_id=42`, firstReplicaAccount).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	write(`[{"produto":{"id":3,"sku":"C"},"quantidade":1}]`)
	if got := items(); got != 1 {
		t.Fatalf("items stored = %d, want 1", got)
	}
	write(`null`)
	if got := items(); got != 1 {
		t.Fatalf("a null item collection cleared the rows: %d", got)
	}
	// An item that omits the product keeps the stored one; a present 0 clears it.
	product := func() *int64 {
		t.Helper()
		var id *int64
		if err := pool.QueryRow(ctx, `SELECT i.product_id FROM replica.order_items i
 JOIN replica.orders o ON o.account_id=i.account_id AND o.id=i.order_id
 WHERE i.account_id=$1 AND o.olist_id=42 AND i.ordinal=0`, firstReplicaAccount).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	write(`[{"produto":{"id":3,"sku":"C"},"quantidade":1}]`)
	write(`[{"quantidade":2}]`)
	if product() == nil {
		t.Fatal("an omitted product cleared the stored item link")
	}
	write(`[{"produto":0,"quantidade":2}]`)
	if product() != nil {
		t.Fatal("a 0 product kept the item link")
	}
	write(`[]`)
	if got := items(); got != 0 {
		t.Fatalf("an empty item array did not clear the rows: %d", got)
	}
}

// A shipping method detail that carries no freight collection must not unlink the
// stored freight methods (0109 review).
func TestShippingFreightNullKeepsLinks(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, "shipping_methods")
	write := func(freight string) {
		t.Helper()
		body := []byte(`{"id":6,"nome":"Method"` + freight + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 6, revision, body)
		})
	}
	linked := func() int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.freight_methods
 WHERE account_id=$1 AND shipping_method_id IS NOT NULL`, firstReplicaAccount).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	write(`,"formasFrete":[{"id":61,"nome":"Freight A"}]`)
	if got := linked(); got != 1 {
		t.Fatalf("freight links = %d, want 1", got)
	}
	write(``)
	if got := linked(); got != 1 {
		t.Fatalf("a detail without the freight collection unlinked it: %d", got)
	}
	write(`,"formasFrete":[]`)
	if got := linked(); got != 0 {
		t.Fatalf("an empty freight collection did not unlink: %d", got)
	}
}

// A reference key that the response omits keeps the stored link, and a present 0
// clears it, in the contact, product and CRM subject writers (0109 review).
func TestReferencePresenceInCatalogueWriters(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	relation := func(query, account string) *int64 {
		t.Helper()
		var id *int64
		if err := pool.QueryRow(ctx, query, account).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	contact := storeDetail(t, "contacts")
	writeContact := func(extra string) {
		t.Helper()
		body := []byte(`{"id":7,"nome":"Customer"` + extra + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return contact(ctx, tx, firstReplicaAccount, 7, revision, body)
		})
	}
	contactSeller := func() *int64 {
		return relation(`SELECT seller_id FROM replica.contacts WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount)
	}
	writeContact(`,"vendedor":{"id":5,"nome":"Seller"}`)
	if contactSeller() == nil {
		t.Fatal("the seller was not stored")
	}
	writeContact(``)
	if contactSeller() == nil {
		t.Fatal("an absent seller cleared the link")
	}
	writeContact(`,"vendedor":0`)
	if contactSeller() != nil {
		t.Fatal("a 0 seller kept the link")
	}

	product := storeDetail(t, "products")
	writeProduct := func(extra string) {
		t.Helper()
		body := []byte(`{"id":800,"descricao":"P","sku":"P","situacao":"A","tipo":"P"` + extra + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return product(ctx, tx, firstReplicaAccount, 800, revision, body)
		})
	}
	brand := func() *int64 {
		return relation(`SELECT brand_id FROM replica.products WHERE account_id=$1 AND olist_id=800`, firstReplicaAccount)
	}
	writeProduct(`,"marca":{"id":3,"nome":"Brand"}`)
	if brand() == nil {
		t.Fatal("the brand was not stored")
	}
	writeProduct(``)
	if brand() == nil {
		t.Fatal("an absent brand cleared the link")
	}
	writeProduct(`,"marca":0`)
	if brand() != nil {
		t.Fatal("a 0 brand kept the link")
	}

	subject := storeDetail(t, "crm_subjects")
	writeSubject := func(extra string) {
		t.Helper()
		body := []byte(`{"id":1,"assunto":"Subject"` + extra + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return subject(ctx, tx, firstReplicaAccount, 1, revision, body)
		})
	}
	stage := func() *int64 {
		return relation(`SELECT crm_stage_id FROM replica.crm_subjects WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount)
	}
	writeSubject(`,"estagio":{"id":2,"descricao":"Stage"}`)
	if stage() == nil {
		t.Fatal("the stage was not stored")
	}
	writeSubject(``)
	if stage() == nil {
		t.Fatal("an absent stage cleared the link")
	}
	writeSubject(`,"estagio":0`)
	if stage() != nil {
		t.Fatal("a 0 stage kept the link")
	}
}

// A record that writes its identity as text keeps its row and its link, in every
// writer that reads a reference or a whole record (0109 review).
func TestTextIdentityStore(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, "products")
	body := []byte(`{"id":800,"descricao":"P","sku":"P","situacao":"A","tipo":"P","tags":[{"id":"7","nome":"Tag"}]}`)
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return store(ctx, tx, firstReplicaAccount, 800, revision, body)
	})
	var tags int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_tags t
 JOIN replica.tags g ON g.account_id=t.account_id AND g.id=t.tag_id
 WHERE t.account_id=$1 AND g.olist_id=7`, firstReplicaAccount).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if tags != 1 {
		t.Fatalf("a text tag identity stored %d links, want 1", tags)
	}

	// A freight record of a shipping method detail, and a whole product record.
	shipping := storeDetail(t, "shipping_methods")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return shipping(ctx, tx, firstReplicaAccount, 6, revision,
			[]byte(`{"id":"6","nome":"Method","formasFrete":[{"id":"61","nome":"Freight A"}]}`))
	})
	var freight int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.freight_methods
 WHERE account_id=$1 AND olist_id=61 AND shipping_method_id IS NOT NULL`, firstReplicaAccount).Scan(&freight); err != nil {
		t.Fatal(err)
	}
	if freight != 1 {
		t.Fatalf("a text freight identity stored %d links, want 1", freight)
	}

	product := storeDetail(t, "products")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return product(ctx, tx, firstReplicaAccount, 801, revision,
			[]byte(`{"id":"801","descricao":"Whole","sku":"W","situacao":"A","tipo":"P"}`))
	})
	var whole int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.products WHERE account_id=$1 AND olist_id=801`, firstReplicaAccount).Scan(&whole); err != nil {
		t.Fatal(err)
	}
	if whole != 1 {
		t.Fatalf("a text identity of a whole record stored %d rows, want 1", whole)
	}
}

// A null or absent component collection of a production process is no
// observation: the stored lines stay and only their steps change. Such details
// cannot tombstone them; an empty array retires them at once (0109 review).
func TestProductProductionNullKeepsComponents(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, "products")
	write := func(production string) {
		t.Helper()
		body := []byte(`{"id":800,"descricao":"Kit","sku":"K","situacao":"A","tipo":"K","producao":` + production + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 800, revision, body)
		})
	}
	state := func() (live int, stages string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM replica.product_manufacturing m
  WHERE (m.account_id,m.parent_product_id)=(p.account_id,p.id) AND m.deleted_at IS NULL),
 COALESCE((SELECT string_agg(s.description,',' ORDER BY s.ordinal) FROM replica.product_manufacturing_stages s
  WHERE (s.account_id,s.product_id)=(p.account_id,p.id) AND s.deleted_at IS NULL),'')
 FROM replica.products p WHERE p.account_id=$1 AND p.olist_id=800`, firstReplicaAccount).Scan(&live, &stages); err != nil {
			t.Fatal(err)
		}
		return live, stages
	}
	write(`{"produtos":[{"produto":{"id":801,"sku":"A"},"quantidade":1},{"produto":{"id":802,"sku":"B"},"quantidade":2}],"etapas":["cut"]}`)
	if live, _ := state(); live != 2 {
		t.Fatalf("components stored = %d, want 2", live)
	}
	// Two details with a null component collection: no observation of the lines.
	write(`{"produtos":null,"etapas":["paint"]}`)
	write(`{"produtos":null,"etapas":["paint"]}`)
	if live, stages := state(); live != 2 || !strings.Contains(stages, "paint") {
		t.Fatalf("a null component collection retired the lines: %d live, stages %q", live, stages)
	}
	write(`{"produtos":[],"etapas":["paint"]}`)
	if live, _ := state(); live != 0 {
		t.Fatalf("an empty component array did not retire the lines: %d live", live)
	}
}

// A detail without items still stores its installments: the two collections are
// independent (0109 review).
func TestOrderInstallmentsAfterNullItems(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	write := func(detail string) {
		t.Helper()
		body := []byte(`{"id":42,"numeroPedido":11` + detail + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, revision, body)
		})
	}
	counts := func() (items, installments int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM replica.order_items i JOIN replica.orders o ON o.account_id=i.account_id AND o.id=i.order_id
  WHERE i.account_id=$1 AND o.olist_id=42),
 (SELECT count(*) FROM replica.order_installments n JOIN replica.orders o ON o.account_id=n.account_id AND o.id=n.order_id
  WHERE n.account_id=$1 AND o.olist_id=42)`, firstReplicaAccount).Scan(&items, &installments); err != nil {
			t.Fatal(err)
		}
		return items, installments
	}
	installment := func(ordinal int) string {
		return `{"formaRecebimento":{"id":6},"meioPagamento":{"id":7},"dias":` + strconv.Itoa(ordinal) + `,"valor":` + strconv.Itoa(ordinal) + `}`
	}
	write(`,"itens":[{"produto":{"id":3,"sku":"C"},"quantidade":1}],"pagamento":{"parcelas":[` + installment(1) + `]}`)
	if items, installments := counts(); items != 1 || installments != 1 {
		t.Fatalf("first detail: %d items, %d installments", items, installments)
	}
	// The items are not observed, the installments are: the items stay and the
	// installments are replaced.
	write(`,"itens":null,"pagamento":{"parcelas":[` + installment(2) + `,` + installment(3) + `]}`)
	if items, installments := counts(); items != 1 || installments != 2 {
		t.Fatalf("null items: %d items, %d installments; want 1 and 2", items, installments)
	}
}

// The list writers of orders and receivables, the tag list, the category detail
// and the CRM action detail keep a stored reference when the key is absent and
// clear it for a present 0 (0109 review).
func TestReferencePresenceInListAndDetailWriters(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	id := func(query string) *int64 {
		t.Helper()
		var value *int64
		if err := pool.QueryRow(ctx, query, firstReplicaAccount).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	storePage := func(spec replica.ResourceSpec, record string) {
		t.Helper()
		page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(record)}}
		page.Page.Limit, page.Page.Offset, page.Page.Total = 1, 0, 1
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return spec.StorePage(ctx, tx, firstReplicaAccount, page, revision, 0, false)
		})
	}

	// The order list writes the contact of its list item.
	orders, _ := replica.ResourceByName(replica.Orders.Name)
	orderContact := func() *int64 {
		return id(`SELECT customer_id FROM replica.orders WHERE account_id=$1 AND olist_id=42`)
	}
	storePage(orders, `{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"Customer"}}`)
	if orderContact() == nil {
		t.Fatal("the order list did not store the contact")
	}
	storePage(orders, `{"id":42,"numeroPedido":11}`)
	if orderContact() == nil {
		t.Fatal("an absent contact cleared the order list link")
	}
	storePage(orders, `{"id":42,"numeroPedido":11,"cliente":0}`)
	if orderContact() != nil {
		t.Fatal("a 0 contact kept the order list link")
	}

	// The receivable list writes the contact of its list item.
	receivables, _ := replica.ResourceByName(replica.Receivables.Name)
	receivableContact := func() *int64 {
		return id(`SELECT contact_id FROM replica.receivables WHERE account_id=$1 AND olist_id=50`)
	}
	storePage(receivables, `{"id":50,"situacao":"aberto","cliente":{"id":7,"nome":"Customer"}}`)
	if receivableContact() == nil {
		t.Fatal("the receivable list did not store the contact")
	}
	storePage(receivables, `{"id":50,"situacao":"aberto"}`)
	if receivableContact() == nil {
		t.Fatal("an absent contact cleared the receivable list link")
	}
	storePage(receivables, `{"id":50,"situacao":"aberto","cliente":0}`)
	if receivableContact() != nil {
		t.Fatal("a 0 contact kept the receivable list link")
	}

	// The tag list writes its group.
	tags, _ := replica.ResourceByName(replica.Tags.Name)
	tagGroup := func() *int64 {
		return id(`SELECT tag_group_id FROM replica.tags WHERE account_id=$1 AND olist_id=11`)
	}
	storePage(tags, `{"id":11,"nome":"Tag","idGrupoTag":3,"nomeGrupoTag":"Group"}`)
	if tagGroup() == nil {
		t.Fatal("the tag list did not store the group")
	}
	storePage(tags, `{"id":11,"nome":"Tag"}`)
	if tagGroup() == nil {
		t.Fatal("an absent tag group cleared the link")
	}
	storePage(tags, `{"id":11,"nome":"Tag","idGrupoTag":0}`)
	if tagGroup() != nil {
		t.Fatal("a 0 tag group kept the link")
	}

	// The category detail writes its parent.
	categoryParent := func() *int64 {
		return id(`SELECT product_category_id FROM replica.product_categories WHERE account_id=$1 AND olist_id=60`)
	}
	category := storeDetail(t, replica.ProductCategories.Name)
	writeCategory := func(extra string) {
		t.Helper()
		body := []byte(`{"id":60,"descricao":"Child"` + extra + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return category(ctx, tx, firstReplicaAccount, 60, revision, body)
		})
	}
	writeCategory(`,"categoriaPai":{"id":61,"descricao":"Parent"}`)
	if categoryParent() == nil {
		t.Fatal("the category detail did not store the parent")
	}
	writeCategory(``)
	if categoryParent() == nil {
		t.Fatal("an absent parent cleared the category link")
	}
	writeCategory(`,"categoriaPai":0`)
	if categoryParent() != nil {
		t.Fatal("a 0 parent kept the category link")
	}

	// The CRM action detail writes its contact.
	if _, err := pool.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision)
 VALUES ($1,1,'{}',0)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.crm_actions (account_id,olist_id,crm_subject_id,raw,revision)
 SELECT account_id,2,id,'{}',0 FROM replica.crm_subjects WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	action, _ := replica.ResourceByName("crm_actions")
	actionContact := func() *int64 {
		return id(`SELECT contact_id FROM replica.crm_actions WHERE account_id=$1 AND olist_id=2`)
	}
	writeAction := func(extra string) {
		t.Helper()
		body := []byte(`{"id":2,"descricao":"Call"` + extra + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return action.Detail.Store(ctx, tx, firstReplicaAccount, 2, revision, body)
		})
	}
	writeAction(`,"idContato":{"id":7,"nome":"Customer"}`)
	if actionContact() == nil {
		t.Fatal("the CRM action detail did not store the contact")
	}
	writeAction(``)
	if actionContact() == nil {
		t.Fatal("an absent contact cleared the CRM action link")
	}
	writeAction(`,"idContato":0`)
	if actionContact() != nil {
		t.Fatal("a 0 contact kept the CRM action link")
	}
}

// A null route body of the receipts is no observation: two of them cannot retire
// a stored receipt (0109 review).
func TestReceiptNullRouteBody(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.ReceivableReceipts.Name)
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.receivables (account_id,olist_id,raw,revision)
 VALUES ($1,500,'{}'::jsonb,$2)`, firstReplicaAccount, revision)
		return err
	})
	write := func(body string) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 500, revision, []byte(body))
		})
	}
	write(`[{"id":100,"idConta":"500"},{"id":101,"idConta":"500"}]`)
	write(`null`)
	write(`null`)
	var live int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE deleted_at IS NULL)
 FROM replica.receivable_receipts WHERE account_id=$1`, firstReplicaAccount).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != 2 {
		t.Fatalf("a null route body retired the receipts: %d live", live)
	}
}

// A parent that writes its identity as text still writes its follow-ups: the
// normalized observation reaches the guard (0109 review).
func TestTextParentIdentityWritesChildren(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	product := storeDetail(t, "products")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return product(ctx, tx, firstReplicaAccount, 801, revision,
			[]byte(`{"id":"801","descricao":"P","sku":"P","situacao":"A","tipo":"P","variacoes":[{"id":9001,"sku":"V"}]}`))
	})
	var variants int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.products v
 JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.parent_product_id
 WHERE v.account_id=$1 AND p.olist_id=801`, firstReplicaAccount).Scan(&variants); err != nil {
		t.Fatal(err)
	}
	if variants != 1 {
		t.Fatalf("a text product identity wrote %d variants, want 1", variants)
	}

	subject := storeDetail(t, "crm_subjects")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return subject(ctx, tx, firstReplicaAccount, 1, revision,
			[]byte(`{"id":"1","assunto":"Subject","data":"2026-01-02","estagio":{"id":2,"descricao":"Stage"}}`))
	})
	var stage *int64
	if err := pool.QueryRow(ctx, `SELECT crm_stage_id FROM replica.crm_subjects WHERE account_id=$1 AND olist_id=1`,
		firstReplicaAccount).Scan(&stage); err != nil {
		t.Fatal(err)
	}
	if stage == nil {
		t.Fatal("a text subject identity skipped the follow-up fields")
	}

	// Only the list adds a service, so the detail needs a listed one.
	serviceSpec, _ := replica.ResourceByName(replica.Services.Name)
	servicePage, err := serviceSpec.DecodePage([]byte(`{"itens":[{"id":1,"nome":"Service"}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return serviceSpec.StorePage(ctx, tx, firstReplicaAccount, servicePage, revision, 0, false)
	})
	service := storeDetail(t, "services")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return service(ctx, tx, firstReplicaAccount, 1, revision,
			[]byte(`{"id":"1","nome":"Service","situacao":"A"}`))
	})
	var status *string
	if err := pool.QueryRow(ctx, `SELECT status FROM replica.services WHERE account_id=$1 AND olist_id=1`,
		firstReplicaAccount).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status == nil {
		t.Fatal("a text service identity skipped the follow-up status")
	}

	cash := storeDetail(t, "cash_entries")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return cash(ctx, tx, firstReplicaAccount, 1, revision,
			[]byte(`{"id":"1","historico":"Entry","data":"2026-01-02","valor":"5,5","contato":{"id":7,"nome":"Contact"}}`))
	})
	var history *string
	if err := pool.QueryRow(ctx, `SELECT history FROM replica.cash_entries WHERE account_id=$1 AND olist_id=1`,
		firstReplicaAccount).Scan(&history); err != nil {
		t.Fatal(err)
	}
	if history == nil {
		t.Fatal("a text cash entry identity skipped the follow-up fields")
	}
}

// The steps of a production process are their own observation: the first detail
// with no component stores them, and a later one without steps keeps them (0109
// review).
func TestProductProductionSteps(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, "products")
	write := func(production string) {
		t.Helper()
		body := []byte(`{"id":800,"descricao":"Kit","sku":"K","situacao":"A","tipo":"K","producao":` + production + `}`)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 800, revision, body)
		})
	}
	stages := func() string {
		t.Helper()
		var value string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(m.description,',' ORDER BY m.ordinal),'') FROM replica.product_manufacturing_stages m
 JOIN replica.products p ON (p.account_id,p.id)=(m.account_id,m.product_id)
 WHERE m.account_id=$1 AND p.olist_id=800 AND m.deleted_at IS NULL`, firstReplicaAccount).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	write(`{"produtos":null,"etapas":["cut","paint"]}`)
	if got := stages(); !strings.Contains(got, "cut") {
		t.Fatalf("the first detail with no component stored no steps: %q", got)
	}
	write(`{"produtos":null}`)
	if got := stages(); !strings.Contains(got, "cut") {
		t.Fatalf("a detail without steps cleared them: %q", got)
	}
}
