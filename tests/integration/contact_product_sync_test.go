//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestContactProductSync(t *testing.T) {
	for _, test := range []struct {
		resource                   replica.Resource
		path, filter, name, column string
	}{
		{replica.Contacts, "/contatos", "dataAtualizacao", "nome", "name"},
		{replica.Products, "/produtos", "dataAlteracao", "descricao", "description"},
	} {
		t.Run(test.resource.Name, func(t *testing.T) {
			ctx := t.Context()
			kind := replicasync.JobKind(test.resource)
			pool := newOrderReplicaPool(t)
			account := firstReplicaAccount
			detail := func(id int64, name string) []byte {
				return fmt.Appendf(nil, `{"id":%d,%q:%q}`, id, test.name, name)
			}
			seed := func(account, name string) int64 {
				t.Helper()
				revision, err := replica.ReserveRevision(ctx, pool)
				if err != nil {
					t.Fatal(err)
				}
				if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
					_, err := replica.StoreRecord(ctx, tx, account, test.resource.Name, revision, detail(1, name), true)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return revision
			}
			stale := seed(account, "order detail")
			seed(secondReplicaAccount, "other account")
			queue := jobs.NewQueue(pool)
			id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind})
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var details []string
			var window string
			var cycle int
			handlers := replicasync.Handlers(pool, func(_ context.Context, selected string, req olist.Request) (*olist.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				if selected != account {
					return nil, errors.New("wrong account")
				}
				var body []byte
				switch req.Path {
				case test.path:
					params, _ := url.ParseQuery(req.RawQuery)
					cycle++
					if params.Get("limit") != "100" || params.Get("offset") != "0" {
						return nil, errors.New("wrong page")
					}
					total := 3
					items := `{"id":1},{"id":2,"situacao":"A"},{"id":3,"situacao":"I"}`
					switch cycle {
					case 2:
						window = params.Get(test.filter)
						items, total = fmt.Sprintf(`{"id":1,%q:"2026-01-01 10:00:00"}`, test.filter), 1
					case 3, 4:
						if params.Has(test.filter) {
							return nil, errors.New("expected a full sweep")
						}
						items, total = fmt.Sprintf(`{"id":1,%q:"2026-01-01 10:00:00"},{"id":2,"situacao":"A"}`, test.filter), 2
					}
					body = fmt.Appendf(nil, `{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
				case test.path + "/1":
					details = append(details, "1")
					body = detail(1, "resource detail")
				case test.path + "/2":
					details = append(details, "2")
					body = detail(2, "active detail")
				case test.path + "/3":
					if cycle >= 3 {
						return &olist.Response{Status: http.StatusNotFound}, nil
					}
					details = append(details, "3")
					body = detail(3, "inactive detail")
				default:
					// A product detail also reads the child routes it does not embed.
					if test.resource == replica.Products && (strings.HasSuffix(req.Path, "/custos") || strings.HasSuffix(req.Path, "/logs-alteracao")) {
						body = []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)
						break
					}
					return nil, errors.New("unexpected sync path")
				}
				return &olist.Response{Status: http.StatusOK, Body: body}, nil
			})
			config := jobs.DefaultConfig()
			config.PollInterval = 5 * time.Millisecond
			runner, err := jobs.NewRunner(queue, config, handlers)
			if err != nil {
				t.Fatal(err)
			}
			runCtx, stop := context.WithCancel(ctx)
			finished := make(chan error, 1)
			go func() { finished <- runner.Run(runCtx) }()
			t.Cleanup(func() {
				stop()
				if err := <-finished; err != nil {
					t.Error(err)
				}
			})
			wait := func(after time.Time) time.Time {
				t.Helper()
				deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				for deadline.Err() == nil {
					var latest time.Time
					if err := pool.QueryRow(deadline, `SELECT c.list_observed_at FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL AND c.list_observed_at>$3
 AND j.next_run_at > statement_timestamp()+interval '1 minute'`, account, test.resource.Name, after, id).Scan(&latest); err == nil {
						waitDetailDrained(t, ctx, pool, account, test.resource)
						return latest
					}
					time.Sleep(10 * time.Millisecond)
				}
				var cp string
				_ = pool.QueryRow(ctx, `SELECT checkpoint::text FROM jobs WHERE id=$1`, id).Scan(&cp)
				t.Fatalf("sync did not finish after %v at %s", after, cp)
				return time.Time{}
			}
			advance := func(after time.Time, full bool) time.Time {
				t.Helper()
				if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp(),
 checkpoint=CASE WHEN $2 THEN checkpoint - 'LastFull' ELSE checkpoint END WHERE id=$1`, id, full); err != nil {
					t.Fatal(err)
				}
				return wait(after)
			}
			initial := wait(time.Unix(0, 0))
			incremental := advance(initial, false)
			mu.Lock()
			calls, from := append([]string(nil), details...), window
			mu.Unlock()
			if !reflect.DeepEqual(calls, []string{"3", "2", "1"}) {
				t.Fatalf("detail order and reuse = %v, want [3 2 1]", calls)
			}
			location, err := time.LoadLocation("America/Sao_Paulo")
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := time.ParseInLocation(time.DateTime, from, location)
			lower := initial.Add(-48 * time.Hour)
			if err != nil || parsed.After(lower) || parsed.Before(lower.Add(-time.Minute)) {
				t.Fatalf("incremental window = %q: %v", from, err)
			}
			if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				_, err := replica.StoreRecord(ctx, tx, account, test.resource.Name, stale, detail(1, "late older detail"), true)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]string{account: "resource detail", secondReplicaAccount: "other account"} {
				var got string
				if err := pool.QueryRow(ctx, `SELECT `+test.column+` FROM `+test.resource.Table()+` WHERE account_id=$1 AND olist_id=1`, key).Scan(&got); err != nil || got != want {
					t.Fatalf("reference name = %q, want %q: %v", got, want, err)
				}
			}
			latest := incremental
			for scan := 1; scan <= 2; scan++ {
				latest = advance(latest, true)
				var missed int
				var deleted bool
				err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM `+test.resource.Table()+` WHERE account_id=$1 AND olist_id=3`, account).Scan(&missed, &deleted)
				if err != nil || missed != scan || deleted != (scan == 2) {
					t.Fatalf("scan %d: missed=%d deleted=%t: %v", scan, missed, deleted, err)
				}
			}
		})
	}
}
