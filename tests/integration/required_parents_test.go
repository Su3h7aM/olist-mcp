//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// insertStockItem writes a stock position and the product that it requires.
func insertStockItem(t *testing.T, pool *pgxpool.Pool, account string, id int64) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `WITH product AS (
 INSERT INTO replica.products (account_id,olist_id,raw,revision) VALUES ($1,$2,'{}',1) RETURNING id)
 INSERT INTO replica.stock_items (account_id,olist_id,product_id,raw,revision) SELECT $1,$2,id,'{}',1 FROM product`,
		account, id); err != nil {
		t.Fatal(err)
	}
}

func TestStockListRequiresProduct(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	w := childWriters{t: t, pool: pool}
	spec := w.spec(replica.StockItems.Name)
	list := func(revision int64, body string) {
		t.Helper()
		w.apply(func(ctx context.Context, tx pgx.Tx) error {
			return spec.StorePage(ctx, tx, firstReplicaAccount,
				replica.ListPage{Items: []json.RawMessage{json.RawMessage(body)}}, revision, 0, false)
		})
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.products (account_id,olist_id,description,raw,revision)
 VALUES ($1,800,'Known','{}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	older := w.revision()
	// Product 800 is replicated, and product 801 needs a reference row.
	list(w.revision(), `{"idProduto":800,"nome":"Known"}`)
	list(w.revision(), `{"idProduto":801,"nome":"Stub"}`)
	list(w.revision(), `{"idProduto":801,"nome":"Stub again"}`)
	list(older, `{"idProduto":801,"nome":"Old"}`)
	if n := w.count(`SELECT count(*) FROM replica.stock_items s
 JOIN replica.products p ON p.account_id=s.account_id AND p.id=s.product_id
 WHERE s.account_id=$1 AND p.olist_id=s.olist_id AND s.olist_id IN (800,801)`); n != 2 {
		t.Fatalf("linked stock rows = %d, want 2", n)
	}
	if n := w.count(`SELECT count(*) FROM replica.products WHERE account_id=$1`); n != 2 {
		t.Fatalf("products = %d, want 2", n)
	}
	_, err := pool.Exec(ctx, `UPDATE replica.stock_items SET product_id=NULL WHERE account_id=$1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
	_, err = pool.Exec(ctx, `INSERT INTO replica.stock_items (account_id,olist_id,raw,revision) VALUES ($1,802,'{}',1)`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
}

func TestCRMChildrenRequireSubject(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	w := childWriters{t: t, pool: pool}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',0)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	for _, resource := range []string{"crm_actions", "crm_annotations"} {
		spec := w.spec(resource)
		w.apply(func(ctx context.Context, tx pgx.Tx) error {
			return spec.StoreParentPage(ctx, tx, firstReplicaAccount, 1, w.revision(),
				replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":2}`)}}, true)
		})
		if n := w.count(`SELECT count(*) FROM ` + spec.Table() + ` WHERE account_id=$1 AND crm_subject_id IS NOT NULL`); n != 1 {
			t.Fatalf("%s rows with a subject = %d, want 1", resource, n)
		}
		_, err := pool.Exec(ctx, `UPDATE `+spec.Table()+` SET crm_subject_id=NULL WHERE account_id=$1`, firstReplicaAccount)
		requireReplicaSQLState(t, err, "23502")
		_, err = pool.Exec(ctx, `INSERT INTO `+spec.Table()+` (account_id,olist_id,raw,revision) VALUES ($1,3,'{}',1)`, firstReplicaAccount)
		requireReplicaSQLState(t, err, "23502")
	}
}

func TestProductTagsReorder(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	w := childWriters{t: t, pool: pool}
	// want lists the live rows in order as tag:group.
	write := func(tags, want string) {
		t.Helper()
		w.detail(w.revision(), replica.Products.Name, 800,
			`{"id":800,"descricao":"P","sku":"P","situacao":"A","tipo":"S","tags":[`+tags+`]}`)
		var got string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(g.olist_id||':'||COALESCE(tg.olist_id::text,'-'),' ' ORDER BY t.ordinal),'')
 FROM replica.product_tags t
 JOIN replica.tags g ON g.account_id=t.account_id AND g.id=t.tag_id
 LEFT JOIN replica.tag_groups tg ON tg.account_id=t.account_id AND tg.id=g.tag_group_id
 WHERE t.account_id=$1 AND t.deleted_at IS NULL`, firstReplicaAccount).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("tags %s: live rows = %q, want %q", tags, got, want)
		}
	}
	const (
		a, plainA = `{"id":11,"nome":"A","idGrupoTag":1}`, `{"id":11,"nome":"A"}`
		b, plainB = `{"id":12,"nome":"B","idGrupoTag":2}`, `{"id":12,"nome":"B"}`
		c         = `{"id":13,"nome":"C"}`
	)
	write(a+","+b+","+c, "11:1 12:2 13:-")
	// A reorder keeps the group that each tag held when the record omits it.
	write(plainB+","+c+","+plainA, "12:2 13:- 11:1")
	write(plainA+","+plainB, "11:1 12:2")
	write(c+","+plainA, "13:- 11:1")
	write(plainA, "11:1")
	write(c+","+plainA, "13:- 11:1")
	write("", "")

	write(a+","+b, "11:1 12:2")
	_, err := pool.Exec(ctx, `INSERT INTO replica.product_tags (account_id,product_id,ordinal,tag_id,raw,revision)
 SELECT account_id,product_id,9,tag_id,'{}',1 FROM replica.product_tags WHERE account_id=$1 AND ordinal=0`, firstReplicaAccount)
	pgerr := requireReplicaSQLState(t, err, "23505")
	if pgerr.ConstraintName != "product_tags_account_product_tag_key" {
		t.Fatalf("constraint = %q", pgerr.ConstraintName)
	}
	// A deleted row does not take part in the constraint.
	if _, err := pool.Exec(ctx, `INSERT INTO replica.product_tags (account_id,product_id,ordinal,tag_id,raw,revision,deleted_at)
 SELECT account_id,product_id,9,tag_id,'{}',1,now() FROM replica.product_tags WHERE account_id=$1 AND ordinal=0`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
}

func TestRequiredParentsUpgradeErrors(t *testing.T) {
	for _, test := range []struct {
		name, insert, state, message string
	}{
		{"stock", `INSERT INTO replica.stock_items (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1)`,
			"23502", "replica.stock_items has rows without product_id"},
		{"actions", `INSERT INTO replica.crm_actions (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1)`,
			"23502", "replica.crm_actions has rows without crm_subject_id"},
		{"annotations", `INSERT INTO replica.crm_annotations (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1)`,
			"23502", "replica.crm_annotations has rows without crm_subject_id"},
		{"tags", `WITH p AS (INSERT INTO replica.products (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1) RETURNING id),
 g AS (INSERT INTO replica.tags (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1) RETURNING id)
 INSERT INTO replica.product_tags (account_id,product_id,tag_id,ordinal,raw,revision)
 SELECT $1,p.id,g.id,o,'{}',1 FROM p,g,generate_series(0,1) o`,
			"23505", "replica.product_tags has duplicate live account_id, product_id and tag_id"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := replicaDatabaseBefore(t, "070_stock_product_crm_subject_product_tags.sql")
			ctx := t.Context()
			if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, test.insert, firstReplicaAccount); err != nil {
				t.Fatal(err)
			}
			pgerr := requireReplicaSQLState(t, storage.Migrate(ctx, pool), test.state)
			if !strings.Contains(pgerr.Message, test.message) {
				t.Fatalf("upgrade error = %v", pgerr)
			}
		})
	}
}
