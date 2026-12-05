//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// fakeFormRoute is one form list route and its detail route.
type fakeFormRoute struct {
	refused bool
	list    []string
	details map[int64]string
}

func (route fakeFormRoute) answer(id string) (*olist.Response, error) {
	if route.refused {
		return &olist.Response{Status: http.StatusForbidden}, nil
	}
	if id == "" {
		body := fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, strings.Join(route.list, ","), len(route.list))
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, err
	}
	if body, ok := route.details[number]; ok {
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	return &olist.Response{Status: http.StatusNotFound}, nil
}

func TestPaymentFormsSweepReadsBothLists(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	// An order names the constant form 1, which no list returns.
	if _, err := pool.Exec(ctx, `INSERT INTO replica.payment_forms (account_id,olist_id,name,reference_item,revision)
 VALUES ($1,1,'Múltiplas','{"id":1}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	const (
		pix          = `{"id":5,"nome":"Pix","situacao":1}`
		receivingPix = `{"id":5,"nome":"Pix","situacao":1,"forma":15}`
		boleto       = `{"id":6,"nome":"Boleto","situacao":1}`
		listedBoleto = `{"id":6,"nome":"Boleto","situacao":1,"forma":5}`
		check        = `{"id":9,"nome":"Cheque","situacao":2}`
	)
	var mutex sync.Mutex
	var receiving, payment fakeFormRoute
	set := func(first, second fakeFormRoute) {
		mutex.Lock()
		defer mutex.Unlock()
		receiving, payment = first, second
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		mutex.Lock()
		defer mutex.Unlock()
		name, id, _ := strings.Cut(strings.TrimPrefix(req.Path, "/"), "/")
		switch name {
		case "formas-recebimento":
			return receiving.answer(id)
		case "formas-pagamento":
			return payment.answer(id)
		}
		return nil, fmt.Errorf("unexpected path %q", req.Path)
	})
	queue := newSyncQueue(t, pool, handlers)
	var after time.Time
	sweep := func() {
		t.Helper()
		after = runResourceSync(t, ctx, pool, queue, firstReplicaAccount, replica.PaymentForms, after)
	}
	mirror := query.NewMirror(pool)
	served := func(operation string, want ...string) {
		t.Helper()
		body, err := mirror.Read(ctx, firstReplicaAccount, operation, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			if body != nil {
				t.Fatalf("%s: mirror served %s, want a read-through", operation, body)
			}
			return
		}
		var got struct {
			Items []any `json:"itens"`
		}
		var expected []any
		if json.Unmarshal(body, &got) != nil || json.Unmarshal([]byte("["+strings.Join(want, ",")+"]"), &expected) != nil ||
			!reflect.DeepEqual(got.Items, expected) {
			t.Fatalf("%s: mirror served %s, want items %v", operation, body, want)
		}
	}
	state := func(want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, `SELECT string_agg(olist_id||CASE WHEN deleted_at IS NULL THEN '' ELSE ':deleted' END, ',' ORDER BY olist_id)
 FROM replica.payment_forms WHERE account_id=$1`, firstReplicaAccount).Scan(&got); err != nil || got != want {
			t.Fatalf("forms %q, want %q: %v", got, want, err)
		}
	}

	// Form 6 is only a receiving form and form 9 only a payment form.
	set(fakeFormRoute{list: []string{receivingPix, listedBoleto}, details: map[int64]string{5: pix, 6: boleto}},
		fakeFormRoute{list: []string{check, pix}, details: map[int64]string{5: pix, 9: check}})
	for range 3 {
		sweep()
	}
	state("1,5,6,9")
	served(replica.ListReceivingForms, receivingPix, listedBoleto)
	served(replica.ListPaymentForms, check, pix)
	var details int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.payment_forms WHERE account_id=$1
 AND olist_id IN (5,6,9) AND detail IS NOT NULL AND NOT detail_pending`, firstReplicaAccount).Scan(&details); err != nil || details != 3 {
		t.Fatalf("loaded details %d: %v", details, err)
	}

	// Neither list returns form 9, but one detail route still does.
	set(fakeFormRoute{list: []string{receivingPix, listedBoleto}, details: map[int64]string{5: pix, 6: boleto}},
		fakeFormRoute{list: []string{pix}, details: map[int64]string{5: pix, 9: check}})
	sweep()
	sweep()
	state("1,5,6,9")
	served(replica.ListPaymentForms, pix)

	set(fakeFormRoute{list: []string{receivingPix, listedBoleto}, details: map[int64]string{5: pix, 6: boleto}},
		fakeFormRoute{list: []string{pix}, details: map[int64]string{5: pix}})
	sweep()
	sweep()
	state("1,5,6,9:deleted")

	// The account loses the receiving routes. The payment list is swept alone,
	// and a form that one route refuses to answer for is not deleted.
	set(fakeFormRoute{refused: true}, fakeFormRoute{list: []string{check, pix}, details: map[int64]string{5: pix, 9: check}})
	sweep()
	sweep()
	state("1,5,6,9")
	served(replica.ListReceivingForms)
	served(replica.ListPaymentForms, check, pix)

	set(fakeFormRoute{list: []string{receivingPix, listedBoleto}, details: map[int64]string{5: pix, 6: boleto}},
		fakeFormRoute{refused: true})
	sweep()
	sweep()
	state("1,5,6,9")
	served(replica.ListReceivingForms, receivingPix, listedBoleto)
	served(replica.ListPaymentForms)
}
