//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestProductCatalogueSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omitBrand atomic.Bool
	var categoryDetails atomic.Int32
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		var body string
		switch req.Path {
		case "/produtos":
			body = `{"itens":[{"id":100,"descricao":"Product","sku":"SKU","situacao":"A"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/produtos/100":
			body = `{"id":100,"descricao":"Product","sku":"SKU","situacao":"A","marca":{"id":7,"nome":"Embedded brand"},"categoria":{"id":9,"nome":"Embedded category","caminhoCompleto":"Root/Child"},"tags":[{"id":11,"nome":"Embedded tag","idGrupoTag":3,"nomeGrupoTag":"Embedded group"}]}`
		case "/produtos/100/custos", "/produtos/100/logs-alteracao":
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, fmt.Errorf("unexpected child paging %q", req.RawQuery)
			}
			body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
		case "/marcas":
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, fmt.Errorf("unexpected brand paging %q", req.RawQuery)
			}
			if omitBrand.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				body = fmt.Sprintf(`{"itens":[{"id":7,"descricao":"Listed brand %s"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name)
			}
		case "/categorias/todas":
			if req.RawQuery != "" {
				return nil, fmt.Errorf("unexpected category paging %q", req.RawQuery)
			}
			body = `{"id":9,"descricao":"Root category","filhas":[{"id":10,"descricao":"Child category","filhas":[]}]}`
			if account == secondReplicaAccount {
				body = "[" + body + "]"
			}
		case "/categorias/9":
			categoryDetails.Add(1)
			body = `{"id":9,"descricao":"Root detail","categoriaPai":null,"filhas":[{"id":10,"descricao":"Child category","filhas":[]}]}`
		case "/categorias/10":
			categoryDetails.Add(1)
			body = `{"id":10,"descricao":"Child detail","categoriaPai":{"id":9,"descricao":"Root category"},"filhas":[]}`
		case "/grupos-tags":
			body = fmt.Sprintf(`{"itens":[{"id":3,"nome":"Listed group %s"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name)
		case "/tags":
			body = fmt.Sprintf(`{"itens":[{"id":11,"nome":"Listed tag %s","idGrupoTag":3,"grupo":"Listed group %s"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name, name)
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
	run := func(resource replica.Resource, account string) time.Time {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(resource)
		id, err := queue.Enqueue(ctx, jobs.Request{
			Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence),
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT c.list_observed_at FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL
  AND c.list_observed_at>$3 AND j.next_run_at>statement_timestamp()+interval '1 minute'`, account, resource.Name, time.Unix(0, 0), id).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, resource)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`, id, resource.Name).Scan(&state, &checkpoint, &lastError)
		t.Fatalf("%s for %s did not finish: state %s, checkpoint %s, error %s", kind, account, state, checkpoint, lastError)
		return time.Time{}
	}

	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		run(replica.Products, account)
		var brand, category, categoryPath, tag, group string
		if err := pool.QueryRow(ctx, `SELECT b.name,c.description,c.full_path FROM replica.products p
 JOIN replica.brands b ON b.account_id=p.account_id AND b.id=p.brand_id
 JOIN replica.product_categories c ON c.account_id=p.account_id AND c.id=p.product_category_id
 WHERE p.account_id=$1 AND p.olist_id=100`, account).Scan(&brand, &category, &categoryPath); err != nil {
			t.Fatal(err)
		}
		if brand != "Embedded brand" || category != "Embedded category" || categoryPath != "Root/Child" {
			t.Fatalf("product references for %s: brand %q, category %q, path %q", account, brand, category, categoryPath)
		}
		if err := pool.QueryRow(ctx, `SELECT t.name,g.name FROM replica.tags t
 JOIN replica.tag_groups g ON g.account_id=t.account_id AND g.id=t.tag_group_id
 WHERE t.account_id=$1 AND t.olist_id=11`, account).Scan(&tag, &group); err != nil {
			t.Fatal(err)
		}
		if tag != "Embedded tag" || group != "Embedded group" {
			t.Fatalf("embedded tag for %s: tag %q, group %q", account, tag, group)
		}
	}

	for _, resource := range []replica.Resource{replica.Brands, replica.TagGroups, replica.Tags, replica.ProductCategories} {
		for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
			run(resource, account)
		}
	}
	if got := categoryDetails.Load(); got != 4 {
		t.Fatalf("category detail calls = %d, want 4", got)
	}
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		name := accountName(account)
		var brand, description, group, tag, tagGroup string
		if err := pool.QueryRow(ctx, `SELECT name,description FROM replica.brands WHERE account_id=$1 AND olist_id=7`, account).Scan(&brand, &description); err != nil {
			t.Fatal(err)
		}
		if brand != "Embedded brand" || description != "Listed brand "+name {
			t.Fatalf("brand list for %s: %q, %q", account, brand, description)
		}
		if err := pool.QueryRow(ctx, `SELECT name FROM replica.tag_groups WHERE account_id=$1 AND olist_id=3`, account).Scan(&group); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT t.name,g.name FROM replica.tags t JOIN replica.tag_groups g ON (g.account_id,g.id)=(t.account_id,t.tag_group_id)
 WHERE t.account_id=$1 AND t.olist_id=11`, account).Scan(&tag, &tagGroup); err != nil {
			t.Fatal(err)
		}
		if group != "Listed group "+name || tag != "Listed tag "+name || tagGroup != "Listed group "+name {
			t.Fatalf("tag list for %s: group %q, tag %q, tag group %q", account, group, tag, tagGroup)
		}
		var count int
		var child, parent, fullPath, treePath string
		var linked, listItem, pending, loaded bool
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_categories WHERE account_id=$1`, account).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT child.description,parent.description,parent.full_path,child.full_path,
 child.product_category_id=parent.id,child.list_item IS NOT NULL,child.detail_pending,child.detail_loaded
 FROM replica.product_categories child JOIN replica.product_categories parent
  ON parent.account_id=child.account_id AND parent.id=child.product_category_id
 WHERE child.account_id=$1 AND child.olist_id=10`, account).Scan(&child, &parent, &fullPath, &treePath, &linked, &listItem, &pending, &loaded); err != nil {
			t.Fatal(err)
		}
		if count != 2 || child != "Child detail" || parent != "Root detail" || fullPath != "Root category" || treePath != "Root category->Child category" || !linked || !listItem || pending || !loaded {
			t.Fatalf("category tree for %s: count %d, child %q, parent %q, path %q, tree path %q, linked %t, list %t, pending %t, loaded %t", account, count, child, parent, fullPath, treePath, linked, listItem, pending, loaded)
		}
	}

	omitBrand.Store(true)
	for wantMissed := 1; wantMissed <= 2; wantMissed++ {
		run(replica.Brands, firstReplicaAccount)
		var missed int
		var deleted bool
		if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.brands
 WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&missed, &deleted); err != nil {
			t.Fatal(err)
		}
		if missed != wantMissed || deleted != (wantMissed == 2) {
			t.Fatalf("brand sweep %d: missed %d, deleted %t", wantMissed, missed, deleted)
		}
	}
	var otherDeleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.brands
 WHERE account_id=$1 AND olist_id=7`, secondReplicaAccount).Scan(&otherDeleted); err != nil {
		t.Fatal(err)
	}
	if otherDeleted {
		t.Fatal("a first-account sweep deleted the second-account brand")
	}
}
