//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// TestProductChildrenSync covers parity group E: the product children that the
// detail embeds and the two routes it does not, with the two-scan tombstone and
// two accounts that share the upstream IDs.
func TestProductChildrenSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var slim, dropped atomic.Bool
	var edit atomic.Int32
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		paged := func() error {
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return fmt.Errorf("unexpected page %q", req.RawQuery)
			}
			return nil
		}
		var body string
		switch req.Path {
		case "/produtos":
			if err := paged(); err != nil {
				return nil, err
			}
			if dropped.Load() {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
				break
			}
			description, total := "Kit product", 2
			if slim.Load() {
				// Every collection needs a changed summary, or the detail is reused.
				description = fmt.Sprintf("Kit product edited %d", edit.Load())
			}
			body = fmt.Sprintf(`{"itens":[{"id":800,"descricao":%q,"sku":"K","situacao":"A"},{"id":801,"descricao":"Simple product","sku":"S","situacao":"A"}],"paginacao":{"limit":100,"offset":0,"total":%d}}`, description, total)
		case "/produtos/800":
			variants := fmt.Sprintf(`{"id":9001,"descricao":"Variant %s","sku":"VA","gtin":"789","precos":{"preco":10.5,"precoPromocional":9.25,"precoCusto":4,"precoCustoMedio":4.5},"estoque":{"controlar":true,"sobEncomenda":false,"diasPreparacao":3,"localizacao":"A1","minimo":1,"maximo":9,"quantidade":7}}`, name)
			if !slim.Load() {
				variants += fmt.Sprintf(`,{"id":9002,"descricao":"Variant %s two","sku":"VB","precos":{"preco":20},"estoque":{"quantidade":2}}`, name)
			}
			body = fmt.Sprintf(`{"id":800,"descricao":"Kit product","sku":"K","situacao":"A","tipo":"K","variacoes":[%s],
 "tags":[{"id":11,"nome":"Tag %s","idGrupoTag":3,"nomeGrupoTag":"Group %s"}],
 "anexos":[{"id":55,"url":"https://example.invalid/a.pdf","externo":true},{"id":56,"url":"https://example.invalid/b.png","externo":false}],
 "kit":[{"produto":{"id":802,"sku":"C","descricao":"Component","tipo":"P"},"quantidade":"2,5"}],
 "producao":{"produtos":[{"produto":{"id":802,"sku":"C","descricao":"Component","tipo":"P"},"quantidade":"3,5"}],"etapas":["cut","paint"]}}`,
				variants, name, name)
		case "/produtos/801":
			body = `{"id":801,"descricao":"Simple product","sku":"S","situacao":"A","tipo":"S"}`
		case "/produtos/800/custos":
			if err := paged(); err != nil {
				return nil, err
			}
			items := `{"id":71,"data":"2026-01-01","saldoAtual":10.5,"saldoAnterior":8,"precoCusto":5,"custoMedio":4.5,"precoVenda":20,"impostosRecuperaveis":1.5}`
			total := 1
			if !slim.Load() {
				items += `,{"id":72,"data":"2026-02-01","saldoAtual":12,"saldoAnterior":10.5,"precoCusto":5.5,"custoMedio":4.75,"precoVenda":21,"impostosRecuperaveis":1.6}`
				total = 2
			}
			body = fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
		case "/produtos/800/logs-alteracao":
			if err := paged(); err != nil {
				return nil, err
			}
			items := `{"id":81,"nomeUsuario":"Ana","acao":"created","origem":"web","descricaoOrigem":"panel","dataHora":"2026-01-15T14:30:00"}`
			total := 1
			if slim.Load() {
				items += `,{"id":82,"nomeUsuario":"Bia","acao":"updated","origem":"api","descricaoOrigem":"integration","dataHora":"2026-02-15T09:00:00"}`
				total = 2
			}
			body = fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
		case "/produtos/801/custos", "/produtos/801/logs-alteracao":
			if err := paged(); err != nil {
				return nil, err
			}
			body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
		case "/produtos/800/variacoes/9001/custos":
			if err := paged(); err != nil {
				return nil, err
			}
			body = fmt.Sprintf(`{"itens":[{"id":91,"data":"2026-01-01","saldoAtual":7,"saldoAnterior":6,"precoCusto":3,"custoMedio":2.5,"precoVenda":11,"impostosRecuperaveis":0.5}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
		case "/produtos/800/variacoes/9002/custos":
			if err := paged(); err != nil {
				return nil, err
			}
			body = `{"itens":[{"id":92,"data":"2026-01-02","saldoAtual":5,"saldoAnterior":4,"precoCusto":2,"custoMedio":1.5,"precoVenda":9,"impostosRecuperaveis":0.4}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})

	var sequence int
	run := func(account string) {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(replica.Products)
		id, err := queue.Enqueue(ctx, jobs.Request{
			Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence),
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT c.last_sync FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL
  AND c.last_sync>$3 AND j.next_run_at>statement_timestamp()+interval '1 minute'`, account, replica.Products.Name, time.Unix(0, 0), id).Scan(&latest)
			if err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError, jobError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,''),j.last_error FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`, id, replica.Products.Name).Scan(&state, &checkpoint, &lastError, &jobError)
		t.Fatalf("product sync for %s did not finish: state %s, checkpoint %s, error %s, job error %s", account, state, checkpoint, lastError, jobError)
	}

	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		run(account)
		name := accountName(account)
		var variant, sku, price, location, quantity, control string
		var preparationDays int64
		if err := pool.QueryRow(ctx, `SELECT v.name,v.sku,v.price::text,v.control::text,v.preparation_days,v.location,v.quantity::text
 FROM replica.product_variants v
 JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.product_id
 WHERE v.account_id=$1 AND p.olist_id=800 AND v.olist_id=9001`, account).Scan(&variant, &sku, &price, &control, &preparationDays, &location, &quantity); err != nil {
			t.Fatal(err)
		}
		if variant != "Variant "+name || sku != "VA" || location != "A1" || price != "10.5" || quantity != "7" || control != "true" || preparationDays != 3 {
			t.Fatalf("variant for %s: name %q, sku %q, price %q, control %q, days %d, location %q, quantity %q",
				account, variant, sku, price, control, preparationDays, location, quantity)
		}
		var costs, variantCosts, tags, kit, manufacturing, attachments, logs int
		for _, query := range []struct {
			target *int
			sql    string
		}{
			{&costs, `SELECT count(*) FROM replica.product_costs c JOIN replica.products p ON p.account_id=c.account_id AND p.id=c.product_id WHERE c.account_id=$1 AND p.olist_id=800 AND c.deleted_at IS NULL`},
			{&variantCosts, `SELECT count(*) FROM replica.product_variant_costs c JOIN replica.product_variants v ON v.account_id=c.account_id AND v.id=c.product_variant_id WHERE c.account_id=$1 AND v.olist_id=9001 AND c.deleted_at IS NULL`},
			{&tags, `SELECT count(*) FROM replica.product_tags t JOIN replica.products p ON p.account_id=t.account_id AND p.id=t.product_id WHERE t.account_id=$1 AND p.olist_id=800 AND t.deleted_at IS NULL`},
			{&kit, `SELECT count(*) FROM replica.product_kit_items k JOIN replica.products p ON p.account_id=k.account_id AND p.id=k.parent_product_id WHERE k.account_id=$1 AND p.olist_id=800 AND k.deleted_at IS NULL`},
			{&manufacturing, `SELECT count(*) FROM replica.product_manufacturing m JOIN replica.products p ON p.account_id=m.account_id AND p.id=m.parent_product_id WHERE m.account_id=$1 AND p.olist_id=800 AND m.deleted_at IS NULL`},
			{&attachments, `SELECT count(*) FROM replica.product_attachments a JOIN replica.products p ON p.account_id=a.account_id AND p.id=a.product_id WHERE a.account_id=$1 AND p.olist_id=800 AND a.deleted_at IS NULL`},
			{&logs, `SELECT count(*) FROM replica.product_change_logs l JOIN replica.products p ON p.account_id=l.account_id AND p.id=l.product_id WHERE l.account_id=$1 AND p.olist_id=800 AND l.deleted_at IS NULL`},
		} {
			if err := pool.QueryRow(ctx, query.sql, account).Scan(query.target); err != nil {
				t.Fatal(err)
			}
		}
		if costs != 2 || variantCosts != 1 || tags != 1 || kit != 1 || manufacturing != 1 || attachments != 2 || logs != 1 {
			t.Fatalf("child rows for %s: costs %d, variant costs %d, tags %d, kit %d, manufacturing %d, attachments %d, logs %d",
				account, costs, variantCosts, tags, kit, manufacturing, attachments, logs)
		}
		var tagGroup, action, stages string
		if err := pool.QueryRow(ctx, `SELECT g.name FROM replica.product_tags t
 JOIN replica.tags r ON r.account_id=t.account_id AND r.id=t.tag_id
 JOIN replica.tag_groups g ON g.account_id=r.account_id AND g.id=r.tag_group_id
 WHERE t.account_id=$1 AND r.olist_id=11`, account).Scan(&tagGroup); err != nil {
			t.Fatal(err)
		}
		if tagGroup != "Group "+name {
			t.Fatalf("tag group for %s = %q", account, tagGroup)
		}
		var costDate string
		var costValue, previous float64
		if err := pool.QueryRow(ctx, `SELECT to_char(c.date,'YYYY-MM-DD'),c.cost_price,c.previous_balance FROM replica.product_costs c
 JOIN replica.products p ON p.account_id=c.account_id AND p.id=c.product_id
 WHERE c.account_id=$1 AND p.olist_id=800 AND c.olist_id=72`, account).Scan(&costDate, &costValue, &previous); err != nil {
			t.Fatal(err)
		}
		if costDate != "2026-02-01" || costValue != 5.5 || previous != 10.5 {
			t.Fatalf("cost for %s: date %q, cost %v, previous %v", account, costDate, costValue, previous)
		}
		var loggedAt time.Time
		if err := pool.QueryRow(ctx, `SELECT l.date_time,l.action FROM replica.product_change_logs l
 JOIN replica.products p ON p.account_id=l.account_id AND p.id=l.product_id
 WHERE l.account_id=$1 AND p.olist_id=800 AND l.olist_id=81`, account).Scan(&loggedAt, &action); err != nil {
			t.Fatal(err)
		}
		if action != "created" || loggedAt.UTC().Format(time.DateTime) != "2026-01-15 14:30:00" {
			t.Fatalf("change log for %s: %q at %s", account, action, loggedAt)
		}
		if err := pool.QueryRow(ctx, `SELECT m.stages::text FROM replica.product_manufacturing m
 JOIN replica.products p ON p.account_id=m.account_id AND p.id=m.parent_product_id
 WHERE m.account_id=$1 AND p.olist_id=800`, account).Scan(&stages); err != nil {
			t.Fatal(err)
		}
		if stages != `["cut", "paint"]` {
			t.Fatalf("manufacturing stages for %s = %s", account, stages)
		}
		var component, kitQuantity string
		if err := pool.QueryRow(ctx, `SELECT c.sku,k.quantity::text FROM replica.product_kit_items k
 JOIN replica.products p ON p.account_id=k.account_id AND p.id=k.parent_product_id
 JOIN replica.products c ON c.account_id=k.account_id AND c.id=k.product_id
 WHERE k.account_id=$1 AND p.olist_id=800`, account).Scan(&component, &kitQuantity); err != nil {
			t.Fatal(err)
		}
		// The kit line sends its quantity with a decimal comma (0109 rule 3).
		if component != "C" || kitQuantity != "2.5" {
			t.Fatalf("kit component for %s = %q quantity %q", account, component, kitQuantity)
		}
	}

	// A changed product detail replaces its children. Two complete collections
	// that do not carry a row retire it.
	slim.Store(true)
	edit.Add(1)
	run(firstReplicaAccount)
	var missedOnce int
	var deletedOnce bool
	if err := pool.QueryRow(ctx, `SELECT v.missed_scans,v.deleted_at IS NOT NULL FROM replica.product_variants v
 JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.product_id
 WHERE v.account_id=$1 AND p.olist_id=800 AND v.olist_id=9002`, firstReplicaAccount).Scan(&missedOnce, &deletedOnce); err != nil {
		t.Fatal(err)
	}
	if missedOnce != 1 || deletedOnce {
		t.Fatalf("after one collection without the variant: missed %d, deleted %t", missedOnce, deletedOnce)
	}
	edit.Add(1)
	run(firstReplicaAccount)
	for _, query := range []struct {
		name string
		sql  string
	}{
		{"variant", `SELECT count(*) FROM replica.product_variants v JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.product_id
 WHERE v.account_id=$1 AND p.olist_id=800 AND v.olist_id=9002 AND v.deleted_at IS NOT NULL`},
		{"cost", `SELECT count(*) FROM replica.product_costs c JOIN replica.products p ON p.account_id=c.account_id AND p.id=c.product_id
 WHERE c.account_id=$1 AND p.olist_id=800 AND c.olist_id=72 AND c.deleted_at IS NOT NULL`},
		{"variant cost", `SELECT count(*) FROM replica.product_variant_costs c JOIN replica.product_variants v ON v.account_id=c.account_id AND v.id=c.product_variant_id
 WHERE c.account_id=$1 AND v.olist_id=9002 AND c.deleted_at IS NOT NULL`},
	} {
		var retired int
		if err := pool.QueryRow(ctx, query.sql, firstReplicaAccount).Scan(&retired); err != nil {
			t.Fatal(err)
		}
		if retired != 1 {
			t.Fatalf("the removed %s is not retired", query.name)
		}
	}
	var logs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_change_logs l
 JOIN replica.products p ON p.account_id=l.account_id AND p.id=l.product_id
 WHERE l.account_id=$1 AND p.olist_id=800 AND l.deleted_at IS NULL`, firstReplicaAccount).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if logs != 2 {
		t.Fatalf("change logs after the second detail = %d, want 2", logs)
	}

	// Only two complete sweeps tombstone the product, and its children follow.
	dropped.Store(true)
	for wantMissed := 1; wantMissed <= 2; wantMissed++ {
		run(firstReplicaAccount)
		var missed int
		var deleted bool
		if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.products
 WHERE account_id=$1 AND olist_id=800`, firstReplicaAccount).Scan(&missed, &deleted); err != nil {
			t.Fatal(err)
		}
		if missed != wantMissed || deleted != (wantMissed == 2) {
			t.Fatalf("product sweep %d: missed %d, deleted %t", wantMissed, missed, deleted)
		}
	}
	var orphan int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_variants v
 JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.product_id
 WHERE v.account_id=$1 AND p.olist_id=800 AND v.deleted_at IS NOT NULL`, firstReplicaAccount).Scan(&orphan); err != nil {
		t.Fatal(err)
	}
	if orphan == 0 {
		t.Fatal("the variants of the deleted product are not retired")
	}
	var other string
	var otherDeleted bool
	if err := pool.QueryRow(ctx, `SELECT v.name,v.deleted_at IS NOT NULL FROM replica.product_variants v
 JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.product_id
 WHERE v.account_id=$1 AND p.olist_id=800 AND v.olist_id=9001`, secondReplicaAccount).Scan(&other, &otherDeleted); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(other, "second") || otherDeleted {
		t.Fatalf("second-account variant = %q, deleted %t", other, otherDeleted)
	}
}
