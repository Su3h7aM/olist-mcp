//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// reserve takes the revision of a read that has not stored its answer yet.
func reserve(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	revision, err := replica.ReserveRevision(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func inTx(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx) error) {
	t.Helper()
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return apply(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
}

// A shipping method detail changes the freight links only when its observation
// wins. Each case reserves both revisions first and chooses the commit order.
func TestShippingDetailObservationOrder(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, "shipping_methods")
	write := func(method, revision int64, freight string) {
		t.Helper()
		body := []byte(`{"id":` + strconv.FormatInt(method, 10) + `,"nome":"Method","formasFrete":` + freight + `}`)
		inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
			return store(ctx, tx, firstReplicaAccount, method, revision, body)
		})
	}
	// linkedTo is the Olist ID of the shipping method of one freight method, or 0.
	linkedTo := func(t *testing.T, freight int64) int64 {
		t.Helper()
		var method int64
		if err := pool.QueryRow(ctx, `SELECT COALESCE(s.olist_id,0) FROM replica.freight_methods f
 LEFT JOIN replica.shipping_methods s ON s.account_id=f.account_id AND s.id=f.shipping_method_id
 WHERE f.account_id=$1 AND f.olist_id=$2`, firstReplicaAccount, freight).Scan(&method); err != nil {
			t.Fatal(err)
		}
		return method
	}

	t.Run("stale detail cannot unlink", func(t *testing.T) {
		older, newer := reserve(t, pool), reserve(t, pool)
		write(1, newer, `[{"id":11,"nome":"Freight"}]`)
		write(1, older, `[]`)
		if got := linkedTo(t, 11); got != 1 {
			t.Fatalf("freight 11 is linked to %d, want 1", got)
		}
	})
	t.Run("stale detail cannot restore a removed link", func(t *testing.T) {
		write(2, reserve(t, pool), `[{"id":21,"nome":"Freight"}]`)
		older, newer := reserve(t, pool), reserve(t, pool)
		write(2, newer, `[]`)
		write(2, older, `[{"id":21,"nome":"Freight"}]`)
		if got := linkedTo(t, 21); got != 0 {
			t.Fatalf("freight 21 is linked to %d, want no link", got)
		}
	})
	t.Run("newer detail updates the links", func(t *testing.T) {
		older, newer := reserve(t, pool), reserve(t, pool)
		write(3, older, `[{"id":31,"nome":"Freight A"}]`)
		write(3, newer, `[{"id":32,"nome":"Freight B"}]`)
		if first, second := linkedTo(t, 31), linkedTo(t, 32); first != 0 || second != 3 {
			t.Fatalf("freight links are %d and %d, want 0 and 3", first, second)
		}
	})
	t.Run("older detail of another method cannot take a freight method", func(t *testing.T) {
		older, newer := reserve(t, pool), reserve(t, pool)
		write(5, newer, `[{"id":41,"nome":"Freight"}]`)
		write(4, older, `[{"id":41,"nome":"Freight"}]`)
		if got := linkedTo(t, 41); got != 5 {
			t.Fatalf("freight 41 is linked to %d, want 5", got)
		}
		write(4, reserve(t, pool), `[{"id":41,"nome":"Freight"}]`)
		if got := linkedTo(t, 41); got != 4 {
			t.Fatalf("freight 41 is linked to %d after a newer detail, want 4", got)
		}
	})
	t.Run("newer embedded summary does not block the first link", func(t *testing.T) {
		older, newer := reserve(t, pool), reserve(t, pool)
		inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
			_, err := replica.StoreRecord(ctx, tx, firstReplicaAccount, "freight_methods", newer,
				[]byte(`{"id":61,"nome":"Freight"}`), false)
			return err
		})
		write(6, older, `[{"id":61,"nome":"Freight"}]`)
		if got := linkedTo(t, 61); got != 6 {
			t.Fatalf("freight 61 is linked to %d, want 6", got)
		}
	})
	// A dependency load stores the same detail through the reference store. It
	// moves the parent revision, so it must carry the links too.
	t.Run("dependency load stores the links", func(t *testing.T) {
		older, newer := reserve(t, pool), reserve(t, pool)
		inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
			_, err := replica.StoreRecord(ctx, tx, firstReplicaAccount, "shipping_methods", newer,
				[]byte(`{"id":7,"nome":"Method","formasFrete":[{"id":71,"nome":"Freight"}]}`), true)
			return err
		})
		write(7, older, `[]`)
		if got := linkedTo(t, 71); got != 7 {
			t.Fatalf("freight 71 is linked to %d, want 7", got)
		}
	})
}

// A CRM action detail does not replace what a newer collection or a newer detail
// stored.
func TestCRMActionDetailObservationOrder(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision)
 VALUES ($1,1,'{}',$2)`, firstReplicaAccount, revision)
		return err
	})
	spec, ok := replica.ResourceByName("crm_actions")
	if !ok || spec.StoreParentPage == nil || spec.Detail.Store == nil {
		t.Fatal("crm actions have no store")
	}
	list := func(revision int64, description string) {
		t.Helper()
		page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":2,"descricao":"` + description + `"}`)}}
		inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
			return spec.StoreParentPage(ctx, tx, firstReplicaAccount, 1, revision, page, true)
		})
	}
	detail := func(revision int64, description string, contact int64) {
		t.Helper()
		body := []byte(`{"id":2,"descricao":"` + description + `","idContato":{"id":` + strconv.FormatInt(contact, 10) + `,"nome":"Customer"}}`)
		inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
			return spec.Detail.Store(ctx, tx, firstReplicaAccount, 2, revision, body)
		})
	}
	check := func(description string, contact int64, pending bool) {
		t.Helper()
		var gotDescription string
		var gotContact int64
		var gotPending bool
		if err := pool.QueryRow(ctx, `SELECT a.description,COALESCE(c.olist_id,0),a.detail_pending FROM replica.crm_actions a
 LEFT JOIN replica.contacts c ON c.account_id=a.account_id AND c.id=a.contact_id
 WHERE a.account_id=$1 AND a.olist_id=2`, firstReplicaAccount).Scan(&gotDescription, &gotContact, &gotPending); err != nil {
			t.Fatal(err)
		}
		if gotDescription != description || gotContact != contact || gotPending != pending {
			t.Fatalf("action = %q, contact %d, pending %t; want %q, %d, %t",
				gotDescription, gotContact, gotPending, description, contact, pending)
		}
	}

	list(reserve(t, pool), "First")
	inFlight := reserve(t, pool)
	list(reserve(t, pool), "Changed")
	detail(inFlight, "First", 7)
	check("Changed", 0, true)

	older, newer := reserve(t, pool), reserve(t, pool)
	detail(newer, "Newer", 8)
	detail(older, "Older", 7)
	check("Newer", 8, false)

	detail(reserve(t, pool), "Latest", 9)
	check("Latest", 9, false)
}
