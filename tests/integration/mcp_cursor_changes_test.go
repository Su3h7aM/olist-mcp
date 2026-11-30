//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestMCPCursorChanges(t *testing.T) {
	for _, mode := range []string{"whole list", "window"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
			account := e.ids[companies[0]]
			spec, _ := replica.ResourceByName(replica.Orders.Name)
			now := time.Now()
			window := replica.MonthWindow("created_at", now)
			day := window.Start.Format(time.DateOnly)
			order := func(id int, date string) json.RawMessage {
				return fmt.Appendf(nil, `{"id":%d,"numeroPedido":%d,"dataCriacao":%q}`, id, id, date)
			}
			revision := func() int64 {
				t.Helper()
				rev, err := replica.ReserveRevision(ctx, e.pool)
				if err != nil {
					t.Fatal(err)
				}
				return rev
			}
			observe := func(items ...json.RawMessage) {
				t.Helper()
				rev := revision()
				if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
					return spec.StorePage(ctx, tx, account, replica.ListPage{Items: items}, rev, 0, false)
				}); err != nil {
					t.Fatal(err)
				}
			}
			first := order(10, day)
			missing := order(5, day)
			// The published list will omit this older row. Reobserving the same
			// payload then changes membership without changing the row's values.
			observe(missing)
			page := replica.ListPage{Items: []json.RawMessage{first, order(20, day), order(30, day), order(40, window.Start.AddDate(0, 0, 1).Format(time.DateOnly))}}
			publish := func(page replica.ListPage, observed time.Time) {
				t.Helper()
				run, rev := revision(), revision()
				if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
					if mode == "window" {
						if err := spec.EnsureWindow(ctx, tx, account, window); err != nil {
							return err
						}
						if err := spec.StoreWindowPage(ctx, tx, account, window, page, run, rev, 0); err != nil {
							return err
						}
						return spec.CompleteWindow(ctx, tx, account, window, run, now, now)
					}
					if _, err := spec.StartSweep(ctx, tx, account, run, true); err != nil {
						return err
					}
					if err := spec.StorePage(ctx, tx, account, page, rev, run, false); err != nil {
						return err
					}
					if err := spec.CompleteSweep(ctx, tx, account, run, int64(len(page.Items)), false); err != nil {
						return err
					}
					_, err := tx.Exec(ctx, `UPDATE replica_coverage SET list_observed_at=$2 WHERE account_id=$1 AND resource='orders'`, account, observed)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			publish(page, now)

			g := e.start()
			g.authorize(companies[0])
			call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args+`}`) }
			const base = `{"entity":"orders","accounts":["empresa_01"]`
			const group = base + `,"count":true,"group_by":[{"field":"created_at","period":"day"}],"limit":1`
			query := base + `,"fields":["id"],"limit":2`
			if mode == "window" {
				query += fmt.Sprintf(`,"where":[{"field":"created_at","operator":"eq","values":[%q]}]`, day)
			}
			listed := call(query)
			if listed.Error != nil || listed.Cursor == "" || len(listed.Rows) != 2 || string(listed.Rows[0].Data) != `{"id":10}` || string(listed.Rows[1].Data) != `{"id":20}` {
				t.Fatalf("first page = %+v", listed)
			}
			resume := fmt.Sprintf(`%s,"cursor":%q`, query, listed.Cursor)
			observe(first)
			if next := call(resume); next.Error != nil || len(next.Rows) == 0 || string(next.Rows[0].Data) != `{"id":30}` {
				t.Fatalf("page after an identical observation = %+v", next)
			}
			if mode == "whole list" {
				// Reversing the upstream order changes scan positions and revision
				// but keeps the same typed rows in the same MCP order.
				resweep := replica.ListPage{Items: slices.Clone(page.Items)}
				slices.Reverse(resweep.Items)
				publish(resweep, now.Add(time.Millisecond))
				if next := call(resume); next.Error != nil || len(next.Rows) != 2 || string(next.Rows[0].Data) != `{"id":30}` {
					t.Fatalf("page after a full re-sweep of the same rows = %+v", next)
				}
			}

			var grouped typedReadResult
			if mode == "whole list" {
				grouped = call(group)
				if grouped.Error != nil || grouped.Cursor == "" || len(grouped.Rows) != 1 || !strings.Contains(string(grouped.Rows[0].Data), `"count":3`) {
					t.Fatalf("first group = %+v", grouped)
				}
			}
			observe(missing)
			assertMCPInvalidCursor(t, call(resume))
			if restarted := call(query); restarted.Error != nil || len(restarted.Rows) != 2 || string(restarted.Rows[0].Data) != `{"id":5}` {
				t.Fatalf("restarted page = %+v", restarted)
			}
			if mode == "whole list" {
				assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q`, group, grouped.Cursor)))
				if restarted := call(group); restarted.Error != nil || len(restarted.Rows) != 1 || !strings.Contains(string(restarted.Rows[0].Data), `"count":4`) {
					t.Fatalf("restarted group = %+v", restarted)
				}
			}
			// A newly inserted identity also invalidates an already issued page.
			listed = call(query)
			observe(order(2, day))
			assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q`, query, listed.Cursor)))
			if mode == "whole list" {
				// The sweep publishes without reconciliation, so it removes IDs 2
				// and 5 from membership without changing or tombstoning those rows.
				listed = call(query)
				publish(page, now.Add(2*time.Millisecond))
				assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q`, query, listed.Cursor)))
				if first := call(query); first.Error != nil || len(first.Rows) != 2 || string(first.Rows[0].Data) != `{"id":10}` {
					t.Fatalf("first page after publication removed rows = %+v", first)
				}
			}
		})
	}
}

func TestMCPCursorCollectionChanges(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	seedMCP(t, e, account, 100, "North")
	g := e.start()
	g.authorize(account)
	discard := errors.New("rollback test observation")
	store := func(items string, rollback bool) {
		t.Helper()
		err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
			revision, err := replica.ReserveRevision(ctx, tx)
			if err != nil {
				return err
			}
			body := []byte(`{"id":42,"numeroPedido":100,"situacao":3,"itens":` + items + `}`)
			if err := replica.StoreOrderDetail(ctx, tx, e.ids[account], 42, revision, body); err != nil {
				return err
			}
			if rollback {
				return discard
			}
			return nil
		})
		if rollback && !errors.Is(err, discard) || !rollback && err != nil {
			t.Fatal(err)
		}
	}
	const base = `{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"limit":1`
	const withItems = base + `,"include":[{"relation":"items","fields":["quantity"],"limit":2}]`
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args+`}`) }
	const items = `[{"quantidade":2,"valorUnitario":3}]`
	store(items, false)
	plain, included := call(base), call(withItems)
	for _, page := range []typedReadResult{plain, included} {
		if page.Error != nil || page.Cursor == "" {
			t.Fatalf("first page = %+v", page)
		}
	}
	plainResume := fmt.Sprintf(`%s,"cursor":%q`, base, plain.Cursor)
	includedResume := fmt.Sprintf(`%s,"cursor":%q`, withItems, included.Cursor)
	store(items, false)
	store(`[]`, true)
	if next := call(includedResume); next.Error != nil || len(next.Rows) != 1 {
		t.Fatalf("page after repeat and rollback = %+v", next)
	}
	store(`[]`, false)
	assertMCPInvalidCursor(t, call(includedResume))
	if next := call(plainResume); next.Error != nil || len(next.Rows) != 1 {
		t.Fatalf("page without the changed collection = %+v", next)
	}
}

func assertMCPInvalidCursor(t *testing.T, result typedReadResult) {
	t.Helper()
	if result.Error == nil || result.Error.Code != "invalid_cursor" || !strings.Contains(result.Error.Message, "without a cursor") {
		t.Fatalf("expected restart hint, got %+v", result)
	}
}
