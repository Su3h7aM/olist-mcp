//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestShipmentSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	targets := map[string]map[string]string{
		"shipments":        {"identification": "text"},
		"orders":           {"order_number": "bigint"},
		"invoices":         {"number": "text"},
		"contacts":         {"name": "text"},
		"shipping_methods": {"name": "text"},
		"freight_methods":  {"name": "text"},
		"carriers":         {"name": "text"},
	}
	var relations []replica.Relation
	for _, name := range []string{"shipments", "shipment_packages"} {
		spec, ok := replica.ResourceByName(name)
		if !ok {
			t.Fatalf("missing registry entry for %s", name)
		}
		for _, relation := range spec.Relations {
			relations = append(relations, replica.Relation{SourceTable: name, SourceColumn: relation.Column,
				TargetTable: relation.Target.Name, TargetFields: targets[relation.Target.Name]})
		}
	}
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}

	queue := jobs.NewQueue(pool)
	var omit, slim atomic.Bool
	var edit atomic.Int32
	var details atomic.Int32
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	fetch := func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		var body string
		switch req.Path {
		case "/expedicao":
			params, err := url.ParseQuery(req.RawQuery)
			if err != nil || params.Get("limit") != "100" {
				return nil, fmt.Errorf("unexpected shipment query %q", req.RawQuery)
			}
			offset := params.Get("offset")
			if offset != "0" {
				return nil, fmt.Errorf("unexpected shipment offset %q", offset)
			}
			if omit.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
				break
			}
			identification := fmt.Sprintf("GROUP-42-%d", edit.Load())
			body = fmt.Sprintf(`{"itens":[{"id":42,"identificacao":%q,"data":"2026-11-29","quantidadeObjetos":2,"formaEnvio":{"id":14,"nome":"Shipping %s"},"undocumented":true}],"paginacao":{"limit":100,"offset":0,"total":1},"undocumentedEnvelope":true}`, identification, name)
		case "/expedicao/42":
			details.Add(1)
			packages := fmt.Sprintf(`{"id":55,"data":"2026-11-29","situacao":"upstream_custom_status","tipoObjeto":"package","idObjeto":900,"dataEmissao":"2026-11-29 10:00:00",
 "venda":{"id":7,"numero":100,"data":"2026-11-28","situacao":6},
 "notaFiscal":{"id":9,"numero":200,"data":"2026-11-28","situacao":6},
 "destinatario":{"id":11,"nome":"Recipient %s","tipoPessoa":"F"},
 "volume":{"embalagem":{"id":3,"tipo":2,"descricao":"Box"},"largura":10.5,"altura":20,"comprimento":30,"diametro":0,"pesoBruto":1.25,"quantidadeVolumes":2},
 "logistica":{"codigoRastreio":"TRACK-%s","urlRastreio":"https://example.invalid/track","possuiValorDeclarado":true,"valorDeclarado":"12,50","possuiAvisoRecebimento":false,"formaFrete":{"id":15,"nome":"Freight"},"transportador":{"id":16,"nome":"Carrier"}},"undocumented":{"kept":true}}`, name, name)
			if !slim.Load() {
				packages += `,{"id":56,"data":"2026-11-29","situacao":"created","venda":{"id":7},"notaFiscal":{"id":0},"destinatario":{"id":0}},{"id":60,"venda":{"id":7},"notaFiscal":{"id":9},"destinatario":{"id":11},"logistica":{"formaFrete":{"id":15},"transportador":{"id":16}}},{"id":61,"venda":{"id":7},"notaFiscal":{"id":9},"destinatario":{"id":11},"logistica":{"formaFrete":{"id":15},"transportador":{"id":16}}},{"id":62,"venda":{"id":7},"notaFiscal":{"id":9},"destinatario":{"id":11},"logistica":{"formaFrete":{"id":15},"transportador":{"id":16}}}`
			} else {
				packages += `,{"id":60,"data":"2026-11-29"},{"id":61,"venda":null,"notaFiscal":null,"destinatario":null,"logistica":{"formaFrete":null,"transportador":null}},{"id":62,"venda":0,"notaFiscal":0,"destinatario":0,"logistica":{"formaFrete":0,"transportador":0}}`
			}
			collection := fmt.Sprintf(`[%s]`, packages)
			body = fmt.Sprintf(`{"id":42,"identificacao":"GROUP-42","data":"2026-11-29","formaEnvio":{"id":14,"nome":"Shipping %s"},"expedicoes":%s}`, name, collection)
		case "/formas-envio/14":
			body = `{"id":14,"nome":"Shipping","tipo":"2","situacao":"1"}`
		case "/pedidos/7":
			if account == firstReplicaAccount {
				body = fmt.Sprintf(`{"id":7,"numeroPedido":100,"situacao":6,"cliente":{"id":11,"nome":"Recipient %s"},"itens":[]}`, name)
			} else {
				return &olist.Response{Status: http.StatusNotFound, Body: []byte(`{"message":"not available"}`)}, nil
			}
		case "/notas/9", "/contatos/11":
			body = `{"message":"not available"}`
			return &olist.Response{Status: http.StatusNotFound, Body: []byte(body)}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	handlers := replicasync.Handlers(pool, fetch)
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	stopRunner := sync.OnceFunc(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stopRunner)

	var sequence int
	run := func(account string, after time.Time) time.Time {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(replica.SyncedResource("shipments"))
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence)})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT c.last_sync FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL AND c.last_sync>$3`, account, replica.SyncedResource("shipments").Name, after, id).Scan(&latest)
			if err == nil {
				// The list finished; its detail job still drains. Misses
				// count only when the detail stores its collection.
				waitDetailDrained(t, ctx, pool, account, replica.SyncedResource("shipments"))
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`, id, replica.SyncedResource("shipments").Name).Scan(&state, &checkpoint, &lastError)
		t.Fatalf("shipment sync did not finish: state %s, checkpoint %s, error %s", state, checkpoint, lastError)
		return time.Time{}
	}

	firstSync := run(firstReplicaAccount, time.Time{})
	run(secondReplicaAccount, time.Time{})
	if got := details.Load(); got != 2 {
		t.Fatalf("shipment detail calls = %d, want 2", got)
	}
	var firstOrderPending, secondOrderPending bool
	if err := pool.QueryRow(ctx, `SELECT detail_pending FROM replica.orders WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&firstOrderPending); err != nil || firstOrderPending {
		t.Fatalf("loaded order pending state = %t, error %v", firstOrderPending, err)
	}
	if err := pool.QueryRow(ctx, `SELECT detail_pending FROM replica.orders WHERE account_id=$1 AND olist_id=7`, secondReplicaAccount).Scan(&secondOrderPending); err != nil || !secondOrderPending {
		t.Fatalf("new order stub pending state = %t, error %v", secondOrderPending, err)
	}
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		name := accountName(account)
		var row struct {
			Identification, Date, ObjectCount, ShippingName string
			Status, ObjectType, IssuedAt                    string
			ObjectID, SaleNumber                            int64
			SaleDate, SaleStatus                            string
			InvoiceNumber                                   int64
			InvoiceDate, InvoiceStatus                      string
			PackagingID                                     int64
			PackagingType, PackagingDescription             string
			Width, Height, Length, Diameter, GrossWeight    float64
			VolumeCount                                     float64
			TrackingCode, TrackingURL, DeclaredValue        string
			HasDeclaredValue, HasDeliveryReceipt            bool
			OrderID, InvoiceID, ContactID                   int64
			FreightMethodID, CarrierID                      int64
			FreightName, CarrierName                        string
		}
		err := pool.QueryRow(ctx, `SELECT s.identification,s.date::text,s.object_count::text,sm.name,
 p.status,p.object_type,to_char(p.issue_date AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS'),p.object_id,p.sale_number,p.sale_date::text,p.sale_status,
 p.invoice_number,p.invoice_date::text,p.invoice_status,p.packaging_id,p.packaging_type,p.packaging_description,
 p.width,p.height,p.length,p.diameter,p.gross_weight,p.volume_count,p.tracking_code,p.tracking_url,p.declared_value::text,
 p.has_declared_value,p.has_delivery_receipt,o.olist_id,i.olist_id,c.olist_id,f.olist_id,ca.olist_id,f.name,ca.name
 FROM replica.shipments s
 JOIN replica.shipping_methods sm ON sm.account_id=s.account_id AND sm.id=s.shipping_method_id
 JOIN replica.shipment_packages p ON p.account_id=s.account_id AND p.shipment_id=s.id AND p.olist_id=55
 LEFT JOIN replica.orders o ON o.account_id=p.account_id AND o.id=p.order_id
 LEFT JOIN replica.invoices i ON i.account_id=p.account_id AND i.id=p.invoice_id
 LEFT JOIN replica.contacts c ON c.account_id=p.account_id AND c.id=p.contact_id
 LEFT JOIN replica.freight_methods f ON f.account_id=p.account_id AND f.id=p.freight_method_id
 LEFT JOIN replica.carriers ca ON ca.account_id=p.account_id AND ca.id=p.carrier_id
 WHERE s.account_id=$1 AND s.olist_id=42`, account).Scan(
			&row.Identification, &row.Date, &row.ObjectCount, &row.ShippingName, &row.Status, &row.ObjectType, &row.IssuedAt,
			&row.ObjectID, &row.SaleNumber, &row.SaleDate, &row.SaleStatus, &row.InvoiceNumber, &row.InvoiceDate, &row.InvoiceStatus,
			&row.PackagingID, &row.PackagingType, &row.PackagingDescription, &row.Width, &row.Height, &row.Length, &row.Diameter,
			&row.GrossWeight, &row.VolumeCount, &row.TrackingCode, &row.TrackingURL, &row.DeclaredValue, &row.HasDeclaredValue,
			&row.HasDeliveryReceipt, &row.OrderID, &row.InvoiceID, &row.ContactID, &row.FreightMethodID, &row.CarrierID,
			&row.FreightName, &row.CarrierName)
		if err != nil {
			t.Fatal(err)
		}
		if row.Identification != "GROUP-42" || row.Date != "2026-11-29" || row.ObjectCount != "2" || row.ShippingName != "Shipping" ||
			row.Status != "upstream_custom_status" || row.ObjectType != "package" || row.IssuedAt != "2026-11-29 13:00:00" || row.ObjectID != 900 ||
			row.SaleNumber != 100 || row.SaleDate != "2026-11-28" || row.SaleStatus != "delivered" || row.InvoiceNumber != 200 ||
			row.InvoiceDate != "2026-11-28" || row.InvoiceStatus != "authorized" || row.PackagingID != 3 || row.PackagingType != "box" ||
			row.PackagingDescription != "Box" || row.Width != 10.5 || row.Height != 20 || row.Length != 30 || row.Diameter != 0 ||
			row.GrossWeight != 1.25 || row.VolumeCount != 2 || row.TrackingCode != "TRACK-"+name || row.TrackingURL != "https://example.invalid/track" ||
			row.DeclaredValue != "12.50" || !row.HasDeclaredValue || row.HasDeliveryReceipt || row.OrderID != 7 || row.InvoiceID != 9 ||
			row.ContactID != 11 || row.FreightMethodID != 15 || row.CarrierID != 16 || row.FreightName != "Freight" || row.CarrierName != "Carrier" {
			t.Fatalf("shipment fields for %s: %+v", name, row)
		}
	}

	var loadedOrderNumber *int64
	if err := pool.QueryRow(ctx, `SELECT o.order_number FROM replica.shipment_packages p
 JOIN replica.orders o ON o.account_id=p.account_id AND o.id=p.order_id
 WHERE p.account_id=$1 AND p.olist_id=55`, firstReplicaAccount).Scan(&loadedOrderNumber); err != nil || loadedOrderNumber == nil || *loadedOrderNumber != 100 {
		t.Fatalf("related order detail = %v, error %v", loadedOrderNumber, err)
	}

	_, err = pool.Exec(ctx, `UPDATE replica.shipment_packages SET contact_id=(SELECT id FROM replica.contacts WHERE account_id=$2 AND olist_id=11)
 WHERE account_id=$1 AND olist_id=55`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23514")

	readThrough := replicasync.NewReadThrough(pool)
	record := func(body string) error {
		t.Helper()
		revision, err := readThrough.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return readThrough.Record(ctx, firstReplicaAccount, replica.GetShipment, 42, revision, nil, []byte(body))
	}
	if err := record(`{"id":42,"expedicoes":null}`); err != nil {
		t.Fatal(err)
	}
	var preserved int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.shipment_packages WHERE account_id=$1 AND deleted_at IS NULL`, firstReplicaAccount).Scan(&preserved); err != nil || preserved != 5 {
		t.Fatalf("null collection changed package rows: count=%d err=%v", preserved, err)
	}

	if err := record(`{"id":42,"expedicoes":[{"id":55},{"id":55}]}`); err == nil {
		t.Fatal("duplicate child IDs were accepted")
	}
	var missed int
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.shipment_packages WHERE account_id=$1 AND olist_id=56`, firstReplicaAccount).Scan(&missed, &deleted); err != nil || missed != 0 || deleted {
		t.Fatalf("duplicate collection changed rows: missed=%d deleted=%t err=%v", missed, deleted, err)
	}

	if err := record(`{"id":42,"expedicoes":[{"id":55,"venda":{"id":7}},{"id":56},{"id":60},{"id":61},{"id":62}]}`); err != nil {
		t.Fatal(err)
	}
	var pending bool
	if err := pool.QueryRow(ctx, `SELECT detail_pending FROM replica.orders WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&pending); err != nil || pending {
		t.Fatalf("embedded order changed existing pending state: %t, error %v", pending, err)
	}

	slim.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		edit.Add(1)
		firstSync = run(firstReplicaAccount, firstSync)
		var deleted bool
		var missed int
		err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL,missed_scans FROM replica.shipment_packages WHERE account_id=$1 AND olist_id=56`, firstReplicaAccount).Scan(&deleted, &missed)
		if err != nil || missed != sweep || deleted != (sweep == 2) {
			t.Fatalf("package collection %d: missed=%d deleted=%t err=%v", sweep, missed, deleted, err)
		}
	}
	var references string
	if err := pool.QueryRow(ctx, `SELECT string_agg(olist_id::text||':'||(order_id IS NULL)::text||':'||
 (invoice_id IS NULL)::text||':'||(contact_id IS NULL)::text||':'||(freight_method_id IS NULL)::text||':'||(carrier_id IS NULL)::text,',' ORDER BY olist_id)
 FROM replica.shipment_packages WHERE account_id=$1 AND olist_id IN (60,61,62)`, firstReplicaAccount).Scan(&references); err != nil || references != "60:false:false:false:false:false,61:true:true:true:true:true,62:true:true:true:true:true" {
		t.Fatalf("absent, null, and zero child references = %q, error %v", references, err)
	}
	omit.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		firstSync = run(firstReplicaAccount, firstSync)
		var deleted bool
		var missed, liveChildren int
		err := pool.QueryRow(ctx, `SELECT s.deleted_at IS NOT NULL,s.missed_scans,
 (SELECT count(*) FROM replica.shipment_packages p WHERE p.account_id=s.account_id AND p.shipment_id=s.id AND p.deleted_at IS NULL)
 FROM replica.shipments s WHERE s.account_id=$1 AND s.olist_id=42`, firstReplicaAccount).Scan(&deleted, &missed, &liveChildren)
		expectedChildren := 0
		if sweep == 1 {
			expectedChildren = 4
		}
		if err != nil || missed != sweep || deleted != (sweep == 2) || liveChildren != expectedChildren {
			t.Fatalf("shipment sweep %d: missed=%d deleted=%t live children=%d err=%v", sweep, missed, deleted, liveChildren, err)
		}
	}
	var other int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.shipment_packages WHERE account_id=$1 AND deleted_at IS NULL`, secondReplicaAccount).Scan(&other); err != nil || other != 5 {
		t.Fatalf("other account live packages=%d err=%v", other, err)
	}
	recordSecond := func(body string) error {
		t.Helper()
		revision, err := readThrough.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return readThrough.Record(ctx, secondReplicaAccount, replica.GetShipment, 42, revision, nil, []byte(body))
	}
	for sweep := 1; sweep <= 2; sweep++ {
		if err := recordSecond(`{"id":42,"expedicoes":[]}`); err != nil {
			t.Fatal(err)
		}
		var live int
		want := 5
		if sweep == 2 {
			want = 0
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.shipment_packages WHERE account_id=$1 AND deleted_at IS NULL`, secondReplicaAccount).Scan(&live); err != nil || live != want {
			t.Fatalf("empty collection sweep %d: live=%d err=%v", sweep, live, err)
		}
	}
}

func TestTypedMCPShipmentPackages(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	slug := companies[0]
	ctx := t.Context()
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica.shipping_methods (account_id,olist_id,name,raw,revision)
 VALUES ($1,14,'Shipping','{"id":14,"nome":"Shipping"}',1)`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica.shipments
 (account_id,olist_id,identification,date,object_count,shipping_method_id,list_item,list_revision,scan_revision,detail,detail_checked_at,raw,revision)
 SELECT $1,42,'GROUP-42','2026-11-29',2,id,'{"id":42}',1,1,'{"id":42}',statement_timestamp(),'{"id":42}',1 FROM replica.shipping_methods
 WHERE account_id=$1 AND olist_id=14`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica.shipment_packages (account_id,olist_id,shipment_id,status,raw,revision)
 SELECT account_id,55,id,'posted','{"id":55,"situacao":"posted"}',1 FROM replica.shipments WHERE account_id=$1 AND olist_id=42`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica.shipments_scan (account_id,revision,ready) VALUES ($1,1,true)
 ON CONFLICT (account_id) DO UPDATE SET revision=1,ready=true`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at,initial_load_done,last_sync)
 VALUES ($1,'shipments',1,statement_timestamp(),true,statement_timestamp())
 ON CONFLICT (account_id,resource) DO UPDATE SET list_revision=1,list_observed_at=statement_timestamp(),initial_load_done=true,last_sync=statement_timestamp()`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(slug)
	actor := admin.Actor{}
	client, err := e.creds.Create(ctx, actor, "Shipment reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, client.Token)
	if err := e.creds.SetPermissions(ctx, actor, client.Credential.ID, []string{slug}, []storage.ModuleGrant{{Scope: catalog.ParseScope("shipping:read")}}); err != nil {
		t.Fatal(err)
	}
	shipmentToken := client.Token
	var visible int
	readTx, err := replica.BeginRead(ctx, e.pool, []string{e.ids[slug]})
	if err != nil {
		t.Fatal(err)
	}
	if err := readTx.QueryRow(ctx, `SELECT count(*) FROM replica.shipments WHERE olist_id=42 AND deleted_at IS NULL`).Scan(&visible); err != nil || visible != 1 {
		_ = readTx.Rollback(ctx)
		t.Fatalf("shipment is not visible to the replica reader: count=%d err=%v", visible, err)
	}
	if err := readTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	before := e.olist.callCount()
	got := readMCP(t, g, shipmentToken, `{"entity":"shipments","accounts":["empresa_01"],"fields":["id","identification"],"include":[{"relation":"packages","fields":["id","status"],"limit":1}],"limit":1}`)
	if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), `"packages"`) || !strings.Contains(string(got.Rows[0].Data), `"posted"`) {
		t.Fatalf("shipment package read = %+v", got)
	}
	if e.olist.callCount() != before {
		t.Fatal("warm shipment read called Olist")
	}
	listing := listMCPSchemas(t, g, shipmentToken)
	read, ok := listing["read"]
	if !ok || read.InputSchema == nil {
		t.Fatal("shipping credential cannot discover read")
	}
	found := false
	for _, entity := range read.InputSchema.Properties["entity"].Enum {
		if entity == "shipments" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("shipments are absent from compact read discovery")
	}
	desc := describeMCPArguments(t, g, shipmentToken, `{"entity":"shipments"}`)
	if desc.Relations["packages"].Target != "shipment_packages" {
		t.Fatal("shipment packages are absent from described relations")
	}
}
