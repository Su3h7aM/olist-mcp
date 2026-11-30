//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

// TestQuoteSync loads the proposal list, its detail with the items, the marker
// route, and the template list, for two accounts that hold the same Olist ID.
func TestQuoteSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omit, omitTemplates atomic.Bool
	var details, markerCalls, templateCalls atomic.Int32
	fetch := func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/orcamentos":
			if req.RawQuery != "limit=100&offset=0" {
				return nil, fmt.Errorf("unexpected quote query %q", req.RawQuery)
			}
			if omit.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				// The list carries a decimal-comma total, an undocumented key in
				// the item, and an undocumented key in the page object (0096).
				body = `{"itens":[{"id":42,"numeroProposta":"P-42","situacao":"Aprovado","data":"2026-11-29","dataProximoContato":"2026-12-05","contato":{"id":7},"nomeModelo":"Model A","valorTotal":"1.234,56","novoCampo":true}],"paginacao":{"limit":100,"offset":0,"total":1},"totalGeral":1}`
			}
		case "/orcamentos/42":
			details.Add(1)
			body = `{"id":42,"numeroProposta":"P-42","situacao":"Aprovado","data":"2026-11-29","dataProximoContato":"2026-12-05",
 "contato":{"id":7},"nomeModelo":"Model A","observacao":"Note","introducao":"Introduction",
 "assinatura":{"saudacao":"Hello","responsavel":"Responsible"},
 "listaPreco":{"id":9},"naturezaOperacao":{"id":5},"vendedor":{"id":8},
 "enderecoAlternativo":{"endereco":"Street","tipoPessoa":"F"},
 "transportador":{"id":4,"idFormaEnvio":3,"idFormaFrete":6},
 "condicoesComerciais":{"tipo":"Parcelas"},"condicoesGerais":{"validade":30},
 "itens":[{"produto":{"id":1,"sku":"SKU-1","descricao":"Product","tipo":"P"},"quantidade":2,"valorUnitario":10.5,
  "descrComplementarOrc":"Additional","prazoDisponibilidade":5}],
 "valorSubtotal":21,"valorTotal":25.25,
 "extras":{"descricao":"Service","total":10,"desconto":"5,00","frete":2.5,"pesoLiq":1.5,"pesoBruto":2},
 "novoCampo":"an undocumented key"}`
		case "/orcamentos/42/marcadores":
			markerCalls.Add(1)
			// A marker can carry more than the contract documents (0096).
			body = `[{"descricao":"Reviewed","cor":"#ff0000","id":9}]`
		case "/orcamentos/modelos":
			templateCalls.Add(1)
			if omitTemplates.Load() && account == firstReplicaAccount {
				body = `[]`
			} else {
				body = `[{"id":77,"nomeModelo":"Template A","situacao":"Modelo","data":"2026-11-01","contato":{"id":7},
 "listaPreco":{"id":9},"naturezaOperacao":{"id":5},"vendedor":{"id":8},"transportador":{"id":4,"idFormaEnvio":3,"idFormaFrete":6},
 "valorTotal":0,"itens":[{"produto":{"id":1},"quantidade":1,"valorUnitario":"10,00"}]}]`
			}
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, replicasync.Handlers(pool, fetch))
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
	run := func(account string, resource replica.Resource, after time.Time) time.Time {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(resource)
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account,
			IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence)})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT c.last_sync FROM replica_coverage c
 JOIN jobs j ON j.account_id=c.account_id AND j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL AND c.last_sync>$3`,
				account, resource.Name, after, id).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, resource)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`,
			id, resource.Name).Scan(&state, &checkpoint, &lastError)
		t.Fatalf("%s sync did not finish: state %s, checkpoint %s, error %s", resource.Name, state, checkpoint, lastError)
		return time.Time{}
	}

	quoteResource := replica.SyncedResource("quotes")
	templateResource := replica.SyncedResource("quote_templates")
	if quoteResource.Name == "" || templateResource.Name == "" {
		t.Fatal("quotes are not scheduled")
	}
	firstSync := run(firstReplicaAccount, quoteResource, time.Time{})
	run(secondReplicaAccount, quoteResource, time.Time{})
	templateSync := run(firstReplicaAccount, templateResource, time.Time{})
	run(secondReplicaAccount, templateResource, time.Time{})
	if got := details.Load(); got != 2 {
		t.Fatalf("quote detail calls = %d, want 2", got)
	}
	// The detail schedules the marker route, so one call per account decides
	// which path fills the markers column.
	if got := markerCalls.Load(); got != 2 {
		t.Fatalf("quote marker calls = %d, want 2", got)
	}
	if got := templateCalls.Load(); got != 2 {
		t.Fatalf("quote template calls = %d, want 2", got)
	}

	checkQuoteRelations(t, pool)

	type quoteRow struct {
		QuoteNumber, Status, Date, NextContact, ModelName, Total, Subtotal, Note, Introduction string
		Signature, AlternativeAddress, Commercial, General                                     string
		ExtrasDescription, ExtrasTotal, Discount, Freight, Net, Gross                          string
		Contact, PriceList, TransactionType, Seller, Carrier, Shipping, FreightMethod          string
		Marker, Detail                                                                         bool
		Pending                                                                                bool
		ItemQuantity, ItemPrice, ItemDescription, ItemTerm, ItemProduct                        string
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount, secondReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	statement := `SELECT q.quote_number,q.status,q.date::text,q.next_contact_at::text,q.model_name,
 q.total_amount::text,q.subtotal_amount::text,q.note,q.introduction,
 q.signature->>'saudacao',q.alternative_address->>'endereco',q.commercial_conditions->>'tipo',q.general_conditions->>'validade',
 q.extras_description,q.extras_total_amount::text,q.discount_amount::text,q.freight_amount::text,q.net_weight::text,q.gross_weight::text,
 c.olist_id::text,pl.olist_id::text,tt.olist_id::text,se.olist_id::text,ca.olist_id::text,sm.olist_id::text,fm.olist_id::text,
 q.markers->0->>'descricao'='Reviewed' AND q.markers->0->>'id'='9',q.detail IS NOT NULL,q.detail_pending,
 i.quantity::text,i.unit_price::text,i.quote_additional_description,i.availability_term::text,p.olist_id::text
 FROM replica.quotes q
 JOIN replica.contacts c ON c.account_id=q.account_id AND c.id=q.contact_id
 JOIN replica.price_lists pl ON pl.account_id=q.account_id AND pl.id=q.price_list_id
 JOIN replica.transaction_types tt ON tt.account_id=q.account_id AND tt.id=q.transaction_type_id
 JOIN replica.sellers se ON se.account_id=q.account_id AND se.id=q.seller_id
 JOIN replica.carriers ca ON ca.account_id=q.account_id AND ca.id=q.carrier_id
 JOIN replica.shipping_methods sm ON sm.account_id=q.account_id AND sm.id=q.shipping_method_id
 JOIN replica.freight_methods fm ON fm.account_id=q.account_id AND fm.id=q.freight_method_id
 JOIN replica.quote_items i ON i.account_id=q.account_id AND i.quote_id=q.id AND i.deleted_at IS NULL
 JOIN replica.products p ON p.account_id=i.account_id AND p.id=i.product_id
 ORDER BY q.account_id`
	query, err := tx.Query(ctx, statement)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(query, pgx.RowToStructByPos[quoteRow])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("quote rows = %d, want 2", len(got))
	}
	for i, row := range got {
		if row.QuoteNumber != "P-42" || row.Status != "approved" || row.Date != "2026-11-29" || row.NextContact != "2026-12-05" || row.ModelName != "Model A" {
			t.Fatalf("quote %d fields: %+v", i, row)
		}
		if row.Total != "25.25" || row.Subtotal != "21" || row.Note != "Note" || row.Introduction != "Introduction" {
			t.Fatalf("quote %d detail: %+v", i, row)
		}
		if row.Signature != "Hello" || row.AlternativeAddress != "Street" || row.Commercial != "Parcelas" || row.General != "30" {
			t.Fatalf("quote %d nested objects: %+v", i, row)
		}
		if row.ExtrasDescription != "Service" || row.ExtrasTotal != "10" || row.Discount != "5.00" || row.Freight != "2.5" ||
			row.Net != "1.5" || row.Gross != "2" {
			t.Fatalf("quote %d extras: %+v", i, row)
		}
		if row.Contact != "7" || row.PriceList != "9" || row.TransactionType != "5" || row.Seller != "8" ||
			row.Carrier != "4" || row.Shipping != "3" || row.FreightMethod != "6" {
			t.Fatalf("quote %d references: %+v", i, row)
		}
		if !row.Marker || !row.Detail || row.Pending {
			t.Fatalf("quote %d markers or detail: %+v", i, row)
		}
		if row.ItemQuantity != "2" || row.ItemPrice != "10.5" || row.ItemDescription != "Additional" || row.ItemTerm != "5" || row.ItemProduct != "1" {
			t.Fatalf("quote %d item: %+v", i, row)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var templates int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.quote_templates
 WHERE deleted_at IS NULL AND model_name='Template A' AND status='model'`).Scan(&templates); err != nil || templates != 2 {
		t.Fatalf("quote templates = %d: %v", templates, err)
	}
	// The items of a template are a typed owned collection with the product key.
	var templateItems int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.quote_template_items i
 JOIN replica.quote_templates t ON t.account_id=i.account_id AND t.id=i.quote_template_id
 JOIN replica.products p ON p.account_id=i.account_id AND p.id=i.product_id
 WHERE i.deleted_at IS NULL AND t.model_name='Template A' AND i.quantity=1 AND i.unit_price=10
 AND p.olist_id=1 AND i.raw#>>'{produto,id}'='1'`).Scan(&templateItems); err != nil || templateItems != 2 {
		t.Fatalf("quote template items = %d: %v", templateItems, err)
	}

	// The detail decides a reference rule: a negative ID fails the observation, a
	// present zero clears the key, a null carrier clears its three links, and an
	// omitted carrier keeps them.
	readThrough := replicasync.NewReadThrough(pool)
	record := func(body string) error {
		revision, err := readThrough.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return readThrough.Record(ctx, firstReplicaAccount, replica.GetQuote, 42, revision, nil, []byte(body))
	}
	links := func() (contact, carrier, shipping, freight, status string) {
		err := pool.QueryRow(ctx, `SELECT COALESCE(c.olist_id::text,''),COALESCE(ca.olist_id::text,''),
 COALESCE(sm.olist_id::text,''),COALESCE(fm.olist_id::text,''),q.status
 FROM replica.quotes q
 LEFT JOIN replica.contacts c ON c.account_id=q.account_id AND c.id=q.contact_id
 LEFT JOIN replica.carriers ca ON ca.account_id=q.account_id AND ca.id=q.carrier_id
 LEFT JOIN replica.shipping_methods sm ON sm.account_id=q.account_id AND sm.id=q.shipping_method_id
 LEFT JOIN replica.freight_methods fm ON fm.account_id=q.account_id AND fm.id=q.freight_method_id
 WHERE q.account_id=$1 AND q.olist_id=42`, firstReplicaAccount).Scan(&contact, &carrier, &shipping, &freight, &status)
		if err != nil {
			t.Fatal(err)
		}
		return contact, carrier, shipping, freight, status
	}
	// A negative ID never reaches StoreReference, which would read it as unset.
	for _, body := range []string{
		`{"id":42,"transportador":{"id":4,"idFormaEnvio":-1}}`,
		`{"id":42,"contato":{"id":-7}}`,
	} {
		if err := record(body); err == nil {
			t.Fatalf("accepted a negative reference ID: %s", body)
		}
	}
	if contact, carrier, shipping, freight, _ := links(); contact != "7" || carrier != "4" || shipping != "3" || freight != "6" {
		t.Fatalf("a negative ID changed the keys: contact %q, carrier %q, shipping %q, freight %q", contact, carrier, shipping, freight)
	}
	// A present zero clears the two methods, and a status word that the enum does
	// not map stays as Olist writes it.
	if err := record(`{"id":42,"situacao":"Aguardando retorno","transportador":{"id":4,"idFormaEnvio":0,"idFormaFrete":0}}`); err != nil {
		t.Fatal(err)
	}
	if contact, carrier, shipping, freight, status := links(); contact != "7" || carrier != "4" || shipping != "" || freight != "" || status != "Aguardando retorno" {
		t.Fatalf("zero methods: contact %q, carrier %q, shipping %q, freight %q, status %q", contact, carrier, shipping, freight, status)
	}
	// An explicit null carrier clears its three links.
	if err := record(`{"id":42,"transportador":null}`); err != nil {
		t.Fatal(err)
	}
	if _, carrier, shipping, _, _ := links(); carrier != "" || shipping != "" {
		t.Fatalf("null carrier: carrier %q, shipping %q", carrier, shipping)
	}
	// An absent carrier keeps the links it does not name.
	if err := record(`{"id":42,"transportador":{"id":4,"idFormaEnvio":3,"idFormaFrete":6}}`); err != nil {
		t.Fatal(err)
	}
	if err := record(`{"id":42,"situacao":"Aprovado"}`); err != nil {
		t.Fatal(err)
	}
	if contact, carrier, shipping, freight, status := links(); contact != "7" || carrier != "4" || shipping != "3" || freight != "6" || status != "approved" {
		t.Fatalf("omitted carrier: contact %q, carrier %q, shipping %q, freight %q, status %q", contact, carrier, shipping, freight, status)
	}

	// A null item collection is no observation (D0079): the rows stay and the
	// collection observation does not move.
	var observedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT items_checked_at FROM replica.quotes
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&observedAt); err != nil || observedAt.IsZero() {
		t.Fatalf("items observation after the detail: %v (%v)", observedAt, err)
	}
	if err := record(`{"id":42,"itens":null}`); err != nil {
		t.Fatal(err)
	}
	var items int
	var after time.Time
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM replica.quote_items i
  WHERE i.account_id=q.account_id AND i.quote_id=q.id AND i.deleted_at IS NULL), q.items_checked_at
 FROM replica.quotes q WHERE q.account_id=$1 AND q.olist_id=42`, firstReplicaAccount).Scan(&items, &after); err != nil ||
		items != 1 || !after.Equal(observedAt) {
		t.Fatalf("null items: %d rows, observation %v (was %v, %v)", items, after, observedAt, err)
	}
	// Two items with the same supplied identity are a contract break.
	for _, body := range []string{
		`{"id":42,"itens":[{"id":7},{"id":7}]}`,
		`{"id":42,"itens":[{"id":7},{"id":"7"}]}`,
	} {
		if err := record(body); err == nil {
			t.Fatalf("accepted duplicate item identities: %s", body)
		}
	}
	// An empty array is a complete collection, and two of them retire the rows.
	for sweep := 1; sweep <= 2; sweep++ {
		if err := record(`{"id":42,"itens":[]}`); err != nil {
			t.Fatal(err)
		}
		var missed, deleted int
		if err := pool.QueryRow(ctx, `SELECT i.missed_scans,CASE WHEN i.deleted_at IS NULL THEN 0 ELSE 1 END
 FROM replica.quote_items i JOIN replica.quotes q ON q.account_id=i.account_id AND q.id=i.quote_id
 WHERE i.account_id=$1 AND q.olist_id=42`, firstReplicaAccount).Scan(&missed, &deleted); err != nil ||
			missed != sweep || deleted != map[int]int{1: 0, 2: 1}[sweep] {
			t.Fatalf("empty items sweep %d: missed %d, deleted %d (%v)", sweep, missed, deleted, err)
		}
	}

	// Restore one item, so the tombstone of the proposal proves the child trigger.
	if err := record(`{"id":42,"itens":[{"produto":{"id":1},"quantidade":1,"valorUnitario":10}]}`); err != nil {
		t.Fatal(err)
	}
	var restored int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.quote_items i
 JOIN replica.quotes q ON q.account_id=i.account_id AND q.id=i.quote_id
 WHERE i.account_id=$1 AND q.olist_id=42 AND i.deleted_at IS NULL`, firstReplicaAccount).Scan(&restored); err != nil || restored != 1 {
		t.Fatalf("restored items = %d: %v", restored, err)
	}

	// One account can never point a quote at the contact of the other account.
	_, err = pool.Exec(ctx, `UPDATE replica.quotes SET contact_id=(SELECT id FROM replica.contacts
 WHERE account_id=$2 AND olist_id=7) WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23514")

	// A proposal that two complete sweeps do not return becomes a tombstone, and
	// the parent trigger tombstones its items.
	omit.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		firstSync = run(firstReplicaAccount, quoteResource, firstSync)
		var missed int
		var deleted, otherDeleted, itemDeleted bool
		err := pool.QueryRow(ctx, `SELECT a.missed_scans,a.deleted_at IS NOT NULL,b.deleted_at IS NOT NULL,
 COALESCE((SELECT bool_or(i.deleted_at IS NOT NULL) FROM replica.quote_items i
  WHERE i.account_id=a.account_id AND i.quote_id=a.id),false)
 FROM replica.quotes a JOIN replica.quotes b ON a.olist_id=b.olist_id
 WHERE a.account_id=$1 AND b.account_id=$2 AND a.olist_id=42`, firstReplicaAccount, secondReplicaAccount).
			Scan(&missed, &deleted, &otherDeleted, &itemDeleted)
		if err != nil || missed != sweep || deleted != (sweep == 2) || otherDeleted || itemDeleted != (sweep == 2) {
			t.Fatalf("sweep %d: missed %d, deleted %t, other deleted %t, item deleted %t (%v)",
				sweep, missed, deleted, otherDeleted, itemDeleted, err)
		}
	}

	omitTemplates.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		templateSync = run(firstReplicaAccount, templateResource, templateSync)
		var missed int
		var deleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.quote_templates
 WHERE account_id=$1 AND olist_id=77`, firstReplicaAccount).Scan(&missed, &deleted)
		if err != nil || missed != sweep || deleted != (sweep == 2) {
			t.Fatalf("template sweep %d: missed %d, deleted %t (%v)", sweep, missed, deleted, err)
		}
	}
}

// checkQuoteRelations proves the four parts of D0067 for every quote relation.
func checkQuoteRelations(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	targets := map[string]map[string]string{
		"quotes":            {"quote_number": "text"},
		"quote_items":       {"quantity": "numeric"},
		"quote_templates":   {"model_name": "text"},
		"contacts":          {"name": "text"},
		"price_lists":       {"name": "text"},
		"transaction_types": {"name": "text"},
		"sellers":           {"name": "text"},
		"carriers":          {"name": "text"},
		"shipping_methods":  {"name": "text"},
		"freight_methods":   {"name": "text"},
		"products":          {"name": "text"},
	}
	for _, table := range []string{"quotes", "quote_items", "quote_templates", "quote_template_items"} {
		spec, ok := replica.ResourceByName(table)
		if !ok {
			t.Fatalf("no resource for %s", table)
		}
		for _, relation := range spec.Relations {
			if err := replica.CheckRelations(t.Context(), pool, []replica.Relation{{
				SourceTable: table, SourceColumn: relation.Column,
				TargetTable: relation.Target.Name, TargetFields: targets[relation.Target.Name],
			}}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestQuoteDeleteLeavesATombstone deletes a quote that the replica does not hold,
// and checks that a list page which started before the delete cannot insert it.
func TestQuoteDeleteLeavesATombstone(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/orcamentos", account),
		writeGrant(http.MethodDelete, "/orcamentos/1", account))
	g := e.start()
	g.authorize(account)
	// The delayed page starts before the delete and arrives after it.
	earlier, err := replica.ReserveRevision(t.Context(), e.pool)
	if err != nil {
		t.Fatal(err)
	}
	created := g.send(g.writeRequest(token, account, http.MethodPost, "/orcamentos", "tombstone-create", `{"observacao":"fictional"}`))
	var quote struct{ ID int64 }
	if created.status != http.StatusOK || json.Unmarshal([]byte(created.body), &quote) != nil || quote.ID <= 0 {
		t.Fatalf("quote creation: %d %s", created.status, created.body)
	}
	// The replica holds no row for the quote, as for a record that no list page
	// has loaded yet.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM replica.quotes WHERE account_id=$1 AND olist_id=$2`,
		e.ids[account], quote.ID); err != nil {
		t.Fatal(err)
	}
	if res := g.send(g.writeRequest(token, account, http.MethodDelete, fmt.Sprintf("/orcamentos/%d", quote.ID), "tombstone-delete", "")); res.status != http.StatusNoContent {
		t.Fatalf("quote deletion = %d %s", res.status, res.body)
	}
	var revision int64
	if err := e.pool.QueryRow(t.Context(), `SELECT revision FROM replica.quotes
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NOT NULL`, e.ids[account], quote.ID).Scan(&revision); err != nil {
		t.Fatalf("no tombstone for the deleted quote: %v", err)
	}
	if revision <= earlier {
		t.Fatalf("tombstone revision %d is not after the delayed page %d", revision, earlier)
	}
	page := fmt.Sprintf(`{"itens":[{"id":%d,"numeroProposta":"P-%d","situacao":"Aprovado"}],"paginacao":{"limit":100,"offset":100,"total":101}}`,
		quote.ID, quote.ID)
	readThrough := replicasync.NewReadThrough(e.pool)
	if err := readThrough.Record(t.Context(), e.ids[account], replica.ListQuotes, 0, earlier,
		url.Values{"limit": {"100"}, "offset": {"100"}}, []byte(page)); err != nil {
		t.Fatal(err)
	}
	var visible int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.quotes
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, e.ids[account], quote.ID).Scan(&visible); err != nil || visible != 0 {
		t.Fatalf("delayed list page revived the deleted quote: %d visible rows (%v)", visible, err)
	}
}

// TestOwnedCollectionObservations checks D0079 at the MCP read: a read that uses
// an owned collection waits for that collection's observation, a read that does
// not use it answers, and an unobserved collection is not invented.
func TestOwnedCollectionObservations(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	id := e.ids[account]
	g := e.start()
	g.authorize(account)
	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		statements := []string{
			`INSERT INTO replica.products (account_id,olist_id,raw,revision,detail,detail_loaded,list_item,list_revision,scan_revision,list_position,synced_at,detail_checked_at)
 VALUES ($1,1,'{}',1,'{}',true,'{}',1,1,0,now(),now())`,
			`INSERT INTO replica.quote_templates (account_id,olist_id,raw,revision,list_item,list_revision,scan_revision,list_position,synced_at,detail_loaded)
 VALUES ($1,1,'{}',1,'{}',1,1,0,now(),true)`,
			`INSERT INTO replica.quote_template_items (account_id,quote_template_id,ordinal,raw,revision,synced_at,quantity)
 VALUES ($1,(SELECT id FROM replica.quote_templates WHERE account_id=$1 AND olist_id=1),0,'{}',1,now(),2)`,
			`INSERT INTO replica_coverage (account_id,resource,list_observed_at,list_revision) VALUES ($1,'products',now(),1)`,
			`INSERT INTO replica_coverage (account_id,resource,list_observed_at,list_revision) VALUES ($1,'quote_templates',now(),1)`,
		}
		for _, statement := range statements {
			if _, err := tx.Exec(t.Context(), statement, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	const (
		productWithKit = `{"entity":"products","accounts":["empresa_01"],"id":1,"fields":["id"],"include":[{"relation":"kit_items","fields":["quantity"],"limit":1}]}`
		templateItems  = `{"entity":"quote_templates","accounts":["empresa_01"],"fields":["id"],"limit":1,"include":[{"relation":"items","fields":["quantity"],"limit":1}]}`
	)
	// The parent fields read without the collection, and the observation of the
	// collection is not invented.
	if page := readMCP(t, g, e.serviceToken, `{"entity":"products","accounts":["empresa_01"],"id":1,"fields":["id"]}`); page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("product without kit = %+v", page.Error)
	}
	if page := readMCP(t, g, e.serviceToken, `{"entity":"quote_templates","accounts":["empresa_01"],"fields":["id"],"limit":1}`); page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("template without items = %+v", page.Error)
	}
	// A known-ID read that uses the collection waits for its observation.
	if page := readMCP(t, g, e.serviceToken, productWithKit); page.Error == nil || len(page.Rows) != 0 {
		t.Fatalf("unobserved collection = %+v", page)
	}
	// A list read answers each template and only withholds its own items.
	if page := readMCP(t, g, e.serviceToken, templateItems); page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("template list with unobserved items = %+v", page.Error)
	}
	// With the observation, the same reads answer the stored rows.
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.products SET kit_items_checked_at=now(),kit_items_revision=1 WHERE account_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	// A filtered list read needs the observation to exist, not to be recent: the
	// sweep completes an embedded collection.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.product_kit_items (account_id,parent_product_id,product_id,ordinal,raw,revision,synced_at,quantity)
 SELECT $1,id,id,0,'{}',1,now(),1 FROM replica.products WHERE account_id=$1 AND olist_id=1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.products SET kit_items_checked_at=now() - interval '1 hour' WHERE account_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	filtered := `{"entity":"products","accounts":["empresa_01"],"fields":["id"],"limit":1,
 "include":[{"relation":"kit_items","fields":["quantity"],"limit":1,"match":true}]}`
	if page := readMCP(t, g, e.serviceToken, filtered); page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("filtered list with an old observation = %+v", page.Error)
	}
	// A list read answers every template: the observed one shows its items, and a
	// template whose list carried itens: null marks them unknown per row (D0079).
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.quote_templates (account_id,olist_id,raw,revision,list_item,list_revision,scan_revision,list_position,synced_at,detail_loaded)
 VALUES ($1,2,'{}',1,'{}',1,1,1,now(),true)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.quote_template_items (account_id,quote_template_id,ordinal,raw,revision,synced_at,quantity)
 VALUES ($1,(SELECT id FROM replica.quote_templates WHERE account_id=$1 AND olist_id=2),0,'{}',1,now(),4)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.quote_templates SET items_checked_at=now(),items_revision=1
 WHERE account_id=$1 AND olist_id=1`, id); err != nil {
		t.Fatal(err)
	}
	// The sweep revision moves; the fixture rows must join the current generation.
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.quote_templates SET
 scan_revision=(SELECT list_revision FROM replica_coverage WHERE account_id=$1 AND resource='quote_templates'),
 list_revision=(SELECT list_revision FROM replica_coverage WHERE account_id=$1 AND resource='quote_templates')
 WHERE account_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	templates := `{"entity":"quote_templates","accounts":["empresa_01"],"fields":["id"],"limit":2,
 "include":[{"relation":"items","fields":["quantity"],"limit":1}]}`
	for range 2 {
		page := readMCP(t, g, e.serviceToken, templates)
		if page.Error != nil || len(page.Rows) != 2 {
			t.Fatalf("template list with items = %+v", page.Error)
		}
		seen := make(map[int64]childPage)
		for _, row := range page.Rows {
			var record struct {
				ID    int64     `json:"id"`
				Items childPage `json:"items"`
			}
			if err := json.Unmarshal(row.Data, &record); err != nil {
				t.Fatal(err)
			}
			seen[record.ID] = record.Items
		}
		if got := seen[1]; len(got.Rows) != 1 || got.Rows[0]["quantity"] != "2" || got.HasMore == nil || *got.HasMore {
			t.Fatalf("observed template items = %+v", got)
		}
		// An unobserved collection does not hold the read: the parent row stays.
		if _, ok := seen[2]; !ok {
			t.Fatalf("the row without an items observation is missing: %v", seen)
		}
	}
	// A proposal carries its items in the detail, and the same rule applies.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.quotes (account_id,olist_id,raw,revision,detail,detail_loaded,detail_checked_at,list_item,list_revision,scan_revision,list_position,synced_at)
 VALUES ($1,1,'{}',1,'{}',true,now(),'{}',1,1,0,now())`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.quote_items (account_id,quote_id,ordinal,raw,revision,synced_at,quantity)
 VALUES ($1,(SELECT id FROM replica.quotes WHERE account_id=$1 AND olist_id=1),0,'{}',1,now(),3)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica_coverage (account_id,resource,list_observed_at,list_revision)
 VALUES ($1,'quotes',now(),1) ON CONFLICT (account_id,resource) DO UPDATE SET list_observed_at=now()`, id); err != nil {
		t.Fatal(err)
	}
	const quoteItems = `{"entity":"quotes","accounts":["empresa_01"],"id":1,"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1}]}`
	// Without the observation the read does not answer: it asks for the detail,
	// and the fake Olist has no such record.
	if page := readMCP(t, g, e.serviceToken, quoteItems); page.Error == nil || len(page.Rows) != 0 {
		t.Fatalf("unobserved quote items = %+v", page)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.quotes SET items_checked_at=now(),items_revision=1 WHERE account_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	page := readMCP(t, g, e.serviceToken, quoteItems)
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("observed quote items = %+v", page.Error)
	}
	var row struct {
		Items childPage `json:"items"`
	}
	if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil || len(row.Items.Rows) != 1 || row.Items.Rows[0]["quantity"] != "3" || row.Items.HasMore == nil || *row.Items.HasMore {
		t.Fatalf("quote items = %+v (%v)", row, err)
	}
}

// TestQuoteTemplateNullItemsAreNoObservation checks that a template list which
// carries itens as null proves nothing for the items of that template.
func TestQuoteTemplateNullItemsAreNoObservation(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	var page atomic.Value
	page.Store(`[{"id":77,"nomeModelo":"Template A","situacao":"Modelo","itens":[{"produto":{"id":1},"quantidade":1,"valorUnitario":10}]}]`)
	fetch := func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/orcamentos/modelos" {
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(page.Load().(string))}, nil
	}
	queue := jobs.NewQueue(pool)
	runner, err := jobs.NewRunner(queue, jobs.DefaultConfig(), replicasync.Handlers(pool, fetch))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		<-stopped
	})
	kind := replicasync.JobKind(replica.SyncedResource("quote_templates"))
	var option time.Time
	run := func() {
		t.Helper()
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount,
			IdempotencyKey: fmt.Sprintf("templates-%d", time.Now().UnixNano())}); err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			if err := pool.QueryRow(deadline, `SELECT last_sync FROM replica_coverage
 WHERE account_id=$1 AND resource='quote_templates' AND initial_load_done AND last_sync>$2`, firstReplicaAccount, option).Scan(&latest); err == nil {
				option = latest
				waitDetailDrained(t, ctx, pool, firstReplicaAccount, replica.SyncedResource("quote_templates"))
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("quote template sync did not finish")
	}
	run()
	var observed, revision int64
	if err := pool.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM items_checked_at)::bigint,items_revision FROM replica.quote_templates
 WHERE account_id=$1 AND olist_id=77`, firstReplicaAccount).Scan(&observed, &revision); err != nil || observed == 0 {
		t.Fatalf("items observation after the list: %d/%d (%v)", observed, revision, err)
	}
	// A null collection is no observation: the stored items and their observation
	// stay as the last array left them.
	page.Store(`[{"id":77,"nomeModelo":"Template A","situacao":"Modelo","itens":null}]`)
	run()
	var after, afterRevision int64
	var items int
	if err := pool.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM items_checked_at)::bigint,items_revision,
 (SELECT count(*) FROM replica.quote_template_items i
  WHERE i.account_id=t.account_id AND i.quote_template_id=t.id AND i.deleted_at IS NULL)
 FROM replica.quote_templates t WHERE t.account_id=$1 AND t.olist_id=77`, firstReplicaAccount).Scan(&after, &afterRevision, &items); err != nil ||
		after != observed || afterRevision != revision || items != 1 {
		t.Fatalf("null items: observation %d/%d (was %d/%d), %d rows (%v)", after, afterRevision, observed, revision, items, err)
	}
}

// TestDeleteObservationKeepsANewerRecord checks that a delayed read-back of an
// earlier delete does not tombstone a record that a newer observation stored.
func TestDeleteObservationKeepsANewerRecord(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	spec, ok := replica.ResourceByName("quotes")
	if !ok {
		t.Fatal("quotes are not registered")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.quotes (account_id,olist_id,raw,revision,synced_at)
 VALUES ($1,42,'{}',11,now())`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	// The delete read-back reserved its revision before the record was created.
	if err := writes.DeleteObservation(ctx, pool, firstReplicaAccount, spec, 42, 0, 10); err != nil {
		t.Fatal(err)
	}
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.quotes
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&deleted); err != nil || deleted {
		t.Fatalf("an older delete tombstoned a newer record: %t (%v)", deleted, err)
	}
	// A newer delete is the confirmed one.
	if err := writes.DeleteObservation(ctx, pool, firstReplicaAccount, spec, 42, 0, 12); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.quotes
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("a newer delete did not tombstone the record: %t (%v)", deleted, err)
	}
}
