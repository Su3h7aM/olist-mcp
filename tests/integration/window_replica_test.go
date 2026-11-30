//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestWindowReplicaReconciliation(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	spec, _ := replica.ResourceByName("orders")
	instant := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	window := replica.MonthWindow("created_at", instant)
	rev := func() int64 {
		t.Helper()
		r, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tx := func(fn func(context.Context, pgx.Tx) error) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return fn(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
	}
	run := func(account string, ids ...int) {
		t.Helper()
		generation, revision := rev(), rev()
		items := make([]json.RawMessage, 0, len(ids))
		for _, id := range ids {
			items = append(items, fmt.Appendf(nil, `{"id":%d,"numeroPedido":%d,"dataCriacao":"2026-11-15"}`, id, id))
		}
		tx(func(ctx context.Context, tx pgx.Tx) error {
			if err := spec.EnsureWindow(ctx, tx, account, window); err != nil {
				return err
			}
			if err := spec.StoreWindowPage(ctx, tx, account, window, replica.ListPage{Items: items}, generation, revision, 0); err != nil {
				return err
			}
			return spec.CompleteWindow(ctx, tx, account, window, generation, instant, instant.Add(time.Second))
		})
	}
	run(firstReplicaAccount, 1, 2)
	invalidRun, invalidRevision := rev(), rev()
	tx(func(ctx context.Context, tx pgx.Tx) error {
		invalid := replica.ListPage{Items: []json.RawMessage{[]byte(`{"id":9,"numeroPedido":9,"dataCriacao":"2026-12-01"}`)}}
		err := spec.StoreWindowPage(ctx, tx, firstReplicaAccount, window, invalid, invalidRun, invalidRevision, 0)
		if !errors.Is(err, replica.ErrWindowUnstable) {
			t.Fatalf("out-of-window row: %v", err)
		}
		return nil
	})
	run(secondReplicaAccount, 1)
	run(firstReplicaAccount, 2)
	var misses int
	if err := pool.QueryRow(ctx, `SELECT misses FROM replica_window_members WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&misses); err != nil || misses != 1 {
		t.Fatalf("first miss = %d: %v", misses, err)
	}
	run(firstReplicaAccount, 1, 2)
	run(firstReplicaAccount, 2)
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.orders WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&deleted); err != nil || deleted {
		t.Fatalf("one miss after positive = %v: %v", deleted, err)
	}
	run(firstReplicaAccount, 2)
	for account, want := range map[string]bool{firstReplicaAccount: true, secondReplicaAccount: false} {
		if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.orders WHERE account_id=$1 AND olist_id=1`, account).Scan(&deleted); err != nil || deleted != want {
			t.Fatalf("tombstone = %v, want %v: %v", deleted, want, err)
		}
	}
	generation, writeRev := rev(), rev()
	tx(func(ctx context.Context, tx pgx.Tx) error {
		return replica.ConfirmOrderWrite(ctx, tx, firstReplicaAccount, 3, writeRev)
	})
	tx(func(ctx context.Context, tx pgx.Tx) error {
		err := spec.CompleteWindow(ctx, tx, firstReplicaAccount, window, generation, instant, instant)
		if !errors.Is(err, replica.ErrSweepChanged) {
			t.Fatalf("write fence: %v", err)
		}
		return nil
	})
}

func TestWindowReplicaDueDateMove(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	spec, _ := replica.ResourceByName("payables")
	nov := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	old, current := replica.MonthWindow("due_date", nov), replica.MonthWindow("due_date", nov.AddDate(0, 1, 0))
	run := func(w replica.Window, date string, work bool) {
		t.Helper()
		generation, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		var page replica.ListPage
		if date != "" {
			page.Items = append(page.Items, fmt.Appendf(nil, `{"id":1,"situacao":"aberto","data":"2026-11-01","dataVencimento":%q}`, date))
		}
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if err := spec.EnsureWindow(ctx, tx, firstReplicaAccount, w); err != nil {
				return err
			}
			if err := spec.StoreWindowPage(ctx, tx, firstReplicaAccount, w, page, generation, revision, 0); err != nil {
				return err
			}
			if !work {
				return replica.ClearWindowRun(ctx, tx, generation)
			}
			return spec.CompleteWindow(ctx, tx, firstReplicaAccount, w, generation, nov, nov)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	run(old, "2026-11-15", true)
	run(current, "", true)
	run(current, "2026-12-15", false)
	var proofs, members int
	err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM replica_window_coverage WHERE generation IS NOT NULL), (SELECT count(*) FROM replica_window_members)`).Scan(&proofs, &members)
	if err != nil || proofs != 0 || members != 1 {
		t.Fatalf("after due move proofs=%d members=%d: %v", proofs, members, err)
	}
	run(current, "2026-12-15", true)
	run(current, "", true)
	run(current, "", true)
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.payables WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&deleted); err != nil || deleted {
		t.Fatalf("movable date tombstoned=%v: %v", deleted, err)
	}
	generation, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	write, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return spec.ConfirmWindowWrite(ctx, tx, firstReplicaAccount, 1, write)
	}); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return spec.CompleteWindow(ctx, tx, firstReplicaAccount, current, generation, nov, nov)
	}); !errors.Is(err, replica.ErrSweepChanged) {
		t.Fatalf("confirmed payable write: %v", err)
	}
	run(current, "2026-12-15", true)

}
