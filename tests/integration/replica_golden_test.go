//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
)

func TestReplicaSnapshotGolden(t *testing.T) {
	contract, err := olistfake.LoadContract(testsupport.ContractPath(t))
	if err != nil {
		t.Fatal(err)
	}
	seed := olistfake.Seed{Access: "test-access", Refresh: "test-refresh"}
	if err := json.Unmarshal([]byte(`{"Records":{"/pedidos/42":{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"Embedded"},"itens":[{"produto":{"id":3,"sku":"sku"},"quantidade":2}]},"/contatos/7":{"id":7,"nome":"Standalone"},"/produtos/3":{"id":3,"sku":"full-sku"}},"Lists":{"/pedidos":{"42":{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Listed"}}}}}`), &seed); err != nil {
		t.Fatal(err)
	}
	fake, err := olistfake.NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	client, err := olist.New(olist.Config{BaseURL: server.URL + olistfake.APIPath, Timeout: 5 * time.Second, MaxResponseBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	pool := newOrderReplicaPool(t)
	queue := jobs.NewQueue(pool)
	if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: replicasync.JobKind(replica.Orders), AccountID: firstReplicaAccount, IdempotencyKey: "golden-orders"}); err != nil {
		t.Fatal(err)
	}
	handlers := replicasync.Handlers(pool, func(ctx context.Context, account string, request olist.Request) (*olist.Response, error) {
		request.Token = seed.Access
		return client.Get(ctx, request)
	})
	runBackoffSteps(t, pool, handlers, replicasync.JobKind(replica.Orders), 2)
	runBackoffSteps(t, pool, handlers, replicasync.DetailJobKind(replica.Orders), 2)

	rows, err := pool.Query(t.Context(), `SELECT table_name FROM information_schema.columns
 WHERE table_schema='replica' AND column_name='account_id' ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	actual := make(map[string]string)
	for _, table := range tables {
		var snapshot []byte
		query := `SELECT COALESCE(jsonb_agg(value ORDER BY value), '[]'::jsonb) FROM
 (SELECT jsonb_build_array(to_jsonb(r)->'raw', to_jsonb(r)->'detail', to_jsonb(r)->'list_item',
 to_jsonb(r)->'markers', to_jsonb(r)->'deleted_at') AS value FROM ` + pgx.Identifier{"replica", table}.Sanitize() + ` r WHERE account_id=$1) rows`
		if err := pool.QueryRow(t.Context(), query, firstReplicaAccount).Scan(&snapshot); err != nil {
			t.Fatal(err)
		}
		if string(snapshot) != "[]" {
			hash := sha256.Sum256(snapshot)
			actual[table] = hex.EncodeToString(hash[:])
		}
	}
	data, err := os.ReadFile("testdata/replica_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]string
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		data, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("replica snapshot differs:\n%s", data)
	}
}
