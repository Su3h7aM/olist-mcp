//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// childWriters runs the registered writers of one account in their own
// transactions.
type childWriters struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (w childWriters) spec(resource string) replica.ResourceSpec {
	w.t.Helper()
	spec, ok := replica.ResourceByName(resource)
	if !ok {
		w.t.Fatalf("unknown resource %s", resource)
	}
	return spec
}

func (w childWriters) apply(apply func(ctx context.Context, tx pgx.Tx) error) {
	w.t.Helper()
	inTx(w.t, w.pool, apply)
}

func (w childWriters) detail(revision int64, resource string, id int64, body string) {
	w.t.Helper()
	store := storeDetail(w.t, resource)
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return store(ctx, tx, firstReplicaAccount, id, revision, []byte(body))
	})
}

func (w childWriters) page(revision int64, resource, item string) {
	w.t.Helper()
	spec := w.spec(resource)
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return spec.StorePage(ctx, tx, firstReplicaAccount, replica.ListPage{Items: []json.RawMessage{json.RawMessage(item)}}, revision, 0, false)
	})
}

// annotations stores one complete walk of the annotations of CRM subject 1.
func (w childWriters) annotations(revision int64, items ...string) {
	w.t.Helper()
	spec := w.spec("crm_annotations")
	page := replica.ListPage{}
	for _, item := range items {
		page.Items = append(page.Items, json.RawMessage(item))
	}
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return spec.StoreParentPage(ctx, tx, firstReplicaAccount, 1, revision, page, true)
	})
}

func (w childWriters) revision() int64 {
	w.t.Helper()
	return reserve(w.t, w.pool)
}

// live counts the live rows of a child table, and the misses of all its rows.
func (w childWriters) live(table string) (live, missed int) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.t.Context(), `SELECT count(*) FILTER (WHERE deleted_at IS NULL),COALESCE(sum(missed_scans),0)
 FROM replica.`+table+` WHERE account_id=$1`, firstReplicaAccount).Scan(&live, &missed); err != nil {
		w.t.Fatal(err)
	}
	return live, missed
}

func (w childWriters) expect(step, table string, live, missed int) {
	w.t.Helper()
	if gotLive, gotMissed := w.live(table); gotLive != live || gotMissed != missed {
		w.t.Fatalf("%s: %s has %d live and %d misses, want %d and %d", step, table, gotLive, gotMissed, live, missed)
	}
}

func (w childWriters) count(query string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), query, firstReplicaAccount).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w childWriters) crmSubject() {
	w.t.Helper()
	revision := w.revision()
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',$2)`, firstReplicaAccount, revision)
		return err
	})
}

// The source of an array selects the deletion rule of the rows that it omits.
func TestChildDeletionBySource(t *testing.T) {
	t.Run("invoice detail", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.detail(w.revision(), "invoices", 600, `{"id":600,"itens":[{"idItem":1},{"idItem":2}],"parcelas":[{"dias":1},{"dias":2}]}`)
		w.detail(w.revision(), "invoices", 600, `{"id":600}`)
		w.detail(w.revision(), "invoices", 600, `{"id":600,"itens":null,"parcelas":null}`)
		w.expect("no observation", "invoice_items", 2, 0)
		w.expect("no observation", "invoice_installments", 2, 0)
		w.detail(w.revision(), "invoices", 600, `{"id":600,"itens":[{"idItem":1}],"parcelas":[{"dias":1}]}`)
		w.expect("omitted", "invoice_items", 1, 1)
		w.expect("omitted", "invoice_installments", 1, 1)
	})

	t.Run("product detail", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		product := `{"id":700,"descricao":"Product","sku":"P","situacao":"A","tipo":"V",`
		w.detail(w.revision(), "products", 700, product+`"variacoes":[{"id":701},{"id":702}],"anexos":[{"id":1},{"id":2}]}`)
		w.detail(w.revision(), "products", 700, product+`"variacoes":[{"id":701}],"anexos":[]}`)
		requireCatalogueRows(t, w.pool, "products", firstReplicaAccount, 700, 701, 702)
		if linked := w.count(`SELECT count(*) FROM replica.products WHERE account_id=$1 AND parent_product_id IS NOT NULL`); linked != 1 {
			t.Fatalf("linked variants = %d, want 1", linked)
		}
		w.expect("empty", "product_attachments", 0, 2)
	})

	t.Run("self-parent variant", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.detail(w.revision(), "products", 702, `{"id":702,"produtoPai":{"id":702}}`)
		w.detail(w.revision(), "products", 700, `{"id":700,"variacoes":[{"id":700},{"id":702,"grade":["green"]}]}`)
		if n := w.count(`SELECT count(*) FROM replica.products WHERE account_id=$1 AND olist_id=702
 AND parent_product_id IS NULL AND detail#>>'{produtoPai,id}'='702' AND variant_grid='["green"]'`); n != 1 {
			t.Fatalf("self-parent variant rows = %d, want 1", n)
		}
	})

	t.Run("list item array", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		two := `{"id":77,"nomeModelo":"T","itens":[{"quantidade":1},{"quantidade":2}]}`
		one := `{"id":77,"nomeModelo":"T","itens":[{"quantidade":1}]}`
		w.page(w.revision(), "quote_templates", two)
		w.page(w.revision(), "quote_templates", one)
		w.expect("first miss", "quote_template_items", 2, 1)
		w.page(w.revision(), "quote_templates", one)
		w.expect("second miss", "quote_template_items", 1, 2)
	})

	t.Run("paginated child route", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.crmSubject()
		w.annotations(w.revision(), `{"id":7}`, `{"id":8}`)
		w.annotations(w.revision(), `{"id":7}`)
		w.expect("first miss", "crm_annotations", 2, 1)
		w.annotations(w.revision(), `{"id":7}`)
		w.expect("second miss", "crm_annotations", 1, 2)
	})
}

// Each case reserves the stale revision first and commits it last. A deletion
// needs one observation only, so an old observation must change nothing.
func TestStaleChildObservations(t *testing.T) {
	// The stock detail writes its balances also when its own upsert lost, so only
	// the parent revision keeps a new row out.
	t.Run("parent revision", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		stale := w.revision()
		w.detail(w.revision(), "stock_items", 800, `{"id":800,"depositos":[{"id":10}]}`)
		w.detail(stale, "stock_items", 800, `{"id":800,"depositos":[{"id":10},{"id":11}]}`)
		w.expect("stale detail", "stock_item_deposits", 1, 0)
	})

	t.Run("row revision", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.crmSubject()
		stale := w.revision()
		w.annotations(w.revision(), `{"id":7,"anotacao":"new"}`, `{"id":8}`)
		w.annotations(stale, `{"id":7,"anotacao":"old"}`)
		// The stale walk neither counts the row that it omits nor overwrites the
		// row that it carries.
		w.expect("stale walk", "crm_annotations", 2, 0)
		if n := w.count(`SELECT count(*) FROM replica.crm_annotations WHERE account_id=$1 AND raw->>'anotacao'='new'`); n != 1 {
			t.Fatalf("stale walk overwrote the newer row: %d", n)
		}
	})

	t.Run("collection revision", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.detail(w.revision(), "receivables", 5, `{"id":5}`)
		receipts := w.spec("receivable_receipts")
		record := func(revision int64, body string) {
			w.apply(func(ctx context.Context, tx pgx.Tx) error {
				return receipts.Detail.StoreChild(ctx, tx, firstReplicaAccount, 5, 0, revision, []byte(body))
			})
		}
		stale := w.revision()
		record(w.revision(), `[]`)
		record(stale, `[{"id":100}]`)
		w.expect("stale answer", "receivable_receipts", 0, 0)
	})

	t.Run("invoice revision", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		stale := w.revision()
		w.detail(w.revision(), "invoices", 601, `{"id":601,"itens":[{"idItem":11}],"parcelas":[{"dias":1}]}`)
		w.detail(stale, "invoices", 601, `{"id":601,"itens":[{"idItem":11},{"idItem":12}],"parcelas":[{"dias":1},{"dias":2}]}`)
		w.expect("stale detail", "invoice_items", 1, 0)
		w.expect("stale detail", "invoice_installments", 1, 0)
	})

	// An item detail can be newer than a later invoice detail, which then must
	// not take the row back.
	t.Run("invoice item row revision", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		invoice := w.spec("invoices")
		parent := w.revision()
		w.detail(parent, "invoices", 602, `{"id":602,"itens":[{"idItem":11}]}`)
		older := w.revision()
		item := w.revision()
		w.apply(func(ctx context.Context, tx pgx.Tx) error {
			return invoice.Detail.StoreRelated(ctx, tx, firstReplicaAccount, 602, parent,
				replica.RelatedRead{Resource: "invoices", Operation: "ObterItemNotaFiscalAction", PathIDs: map[string]int64{"idNota": 602, "idItem": 11}},
				item, []byte(`{"id":11}`))
		})
		w.detail(older, "invoices", 602, `{"id":602,"itens":[{"idItem":11}]}`)
		var stored int64
		if err := w.pool.QueryRow(t.Context(), `SELECT revision FROM replica.invoice_items WHERE account_id=$1 AND olist_id=11`,
			firstReplicaAccount).Scan(&stored); err != nil || stored != item {
			t.Fatalf("item revision = %d, want %d: %v", stored, item, err)
		}
	})

	// The stale page is still the newest list observation of the contact, so only
	// the parent revision keeps its types out.
	t.Run("contact types", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		w.page(w.revision(), "contacts", `{"id":1,"tipos":[{"id":9}]}`)
		stale := w.revision()
		w.detail(w.revision(), "contacts", 1, `{"id":1}`)
		w.page(stale, "contacts", `{"id":1,"tipos":[{"id":99}]}`)
		if n := w.count(`SELECT count(*) FROM replica.contact_type_memberships m JOIN replica.contact_types t ON t.id=m.contact_type_id WHERE m.account_id=$1 AND t.olist_id=9`); n != 1 {
			t.Fatalf("stale page changed the types: %d", n)
		}
	})

	// An embedded seller is newer than the page, and the page is the first list
	// observation of the seller, so only the row revision keeps its contact out.
	t.Run("seller contact", func(t *testing.T) {
		w := childWriters{t, newOrderReplicaPool(t)}
		stale := w.revision()
		newer := w.revision()
		w.apply(func(ctx context.Context, tx pgx.Tx) error {
			_, err := replica.StoreRecord(ctx, tx, firstReplicaAccount, "sellers", newer, []byte(`{"id":2,"nome":"Embedded"}`), false)
			return err
		})
		w.page(stale, "sellers", `{"id":2,"contato":{"id":3}}`)
		if n := w.count(`SELECT count(*) FROM replica.sellers WHERE account_id=$1 AND list_item IS NOT NULL AND contact_id IS NULL`); n != 1 {
			t.Fatalf("stale page linked the contact: %d", n)
		}
	})
}
