//go:build integration

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestMirrorMutationReadBack(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/produtos", account),
		writeGrant(http.MethodDelete, "/produtos/1", account), writeGrant(http.MethodPut, "/contatos/1/pessoas/1", account))
	g := e.start()
	g.authorize(account)
	// replay sends one write two times with the same key.
	replay := func(method, route, key, body string, status int) {
		t.Helper()
		for range 2 {
			if res := g.send(g.writeRequest(token, account, method, route, key, body)); res.status != status {
				t.Fatalf("%s %s = %d %s, want %d", method, route, res.status, res.body, status)
			}
		}
	}
	e.assertError(g.send(g.writeRequest(token, account, http.MethodPost, "/produtos", "invalid-body", `{`)), http.StatusBadRequest, "invalid_request")
	if e.olist.callCount() != 0 {
		t.Fatal("invalid body reached Olist")
	}
	const productBody = `{"sku":"fixture","descricao":"Fictional product","tipo":"S"}`
	e.olist.replyToWrite(http.MethodPost, "/produtos", writeReply{status: http.StatusOK, body: `{"id":34}`, check: func(r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != productBody {
			t.Error("product mutation changed the contract body")
		}
	}})
	e.olist.reply("/produtos/34", `{"id":34,"sku":"fixture","descricao":"Fictional product","tipo":"S","situacao":"A"}`)
	replay(http.MethodPost, "/produtos", "create-product", productBody, http.StatusOK)
	var name string
	if err := e.pool.QueryRow(t.Context(), `SELECT description FROM replica.products WHERE account_id=$1 AND olist_id=34 AND deleted_at IS NULL`, e.ids[account]).Scan(&name); err != nil || name != "Fictional product" {
		t.Fatalf("replica product = %q, %v", name, err)
	}

	const contact, person int64 = 42, 9007199254740993
	contactPath := fmt.Sprintf("/contatos/%d", contact)
	e.olist.replyToWrite(http.MethodPut, fmt.Sprintf("%s/pessoas/%d", contactPath, person), writeReply{status: http.StatusNoContent})
	e.olist.reply(contactPath, fmt.Sprintf(`{"id":%d,"nome":"Fictional contact","contatos":[{"id":%d,"nome":"Updated person"}]}`, contact, person))
	replay(http.MethodPut, fmt.Sprintf("%s/pessoas/%d", contactPath, person), "update-person", `{"nome":"Updated person"}`, http.StatusNoContent)
	if err := e.pool.QueryRow(t.Context(), `SELECT p.name FROM replica.contact_people p JOIN replica.contacts c ON c.id=p.contact_id
 WHERE c.account_id=$1 AND c.olist_id=$2 AND p.olist_id=$3`, e.ids[account], contact, person).Scan(&name); err != nil || name != "Updated person" {
		t.Fatalf("replica contact person = %q, %v", name, err)
	}

	e.olist.replyToWrite(http.MethodDelete, "/produtos/34", writeReply{status: http.StatusNoContent})
	e.olist.script(account, fault{}, fault{status: http.StatusNotFound})
	replay(http.MethodDelete, "/produtos/34", "delete-product", "", http.StatusNoContent)
	var deleted bool
	if err := e.pool.QueryRow(t.Context(), `SELECT deleted_at IS NOT NULL FROM replica.products WHERE account_id=$1 AND olist_id=34`, e.ids[account]).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("product tombstone = %t, %v", deleted, err)
	}
	if got := e.olist.callCount(); got != 6 {
		t.Fatalf("%d upstream calls, want three writes and three read-backs", got)
	}
}

func TestMirrorMutationReplayAcrossFamilies(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	grantsByScope := make(map[catalog.Scope]storage.ModuleGrant)
	type example struct{ method, path, media, family string }
	var examples []example
	seen := make(map[[2]string]bool)
	for _, op := range catalog.Operations() {
		if !op.MirrorWrite() {
			continue
		}
		key := [2]string{op.Tag, op.Method}
		if seen[key] || op.WriteMedia == "multipart/form-data" {
			continue
		}
		seen[key] = true
		path := op.Path
		for index, param := range op.PathParams {
			path = strings.Replace(path, "{"+param.Name+"}", fmt.Sprint(index+1), 1)
		}
		examples = append(examples, example{op.Method, path, op.WriteMedia, op.Tag})
		grantsByScope[op.Scope()] = writeGrant(op.Method, path, account)
	}
	var grants []storage.ModuleGrant
	for _, grant := range grantsByScope {
		grants = append(grants, grant)
	}
	token := e.writer([]string{account}, grants...)
	g := e.start()
	g.authorize(account)
	// A successful write lets the Gateway learn the fake's limit before the refusals.
	const warmupPath = "/produtos/1"
	e.olist.replyToWrite(http.MethodDelete, warmupPath, writeReply{status: http.StatusNoContent})
	e.olist.replyToWrite(http.MethodGet, warmupPath, writeReply{status: http.StatusNotFound})
	if res := g.send(g.writeRequest(token, account, http.MethodDelete, warmupPath, "budget-warmup", "")); res.status != http.StatusNoContent {
		t.Fatalf("budget warmup returned %d %s", res.status, res.body)
	}
	for index, example := range examples {
		t.Run(example.family+"/"+example.method, func(t *testing.T) {
			// The fake refuses the body. A recorded refusal must also replay, and it needs no read-back.
			const refusal = `{"mensagem":"Fictional upstream validation error"}`
			e.olist.replyToWrite(example.method, example.path, writeReply{status: http.StatusBadRequest, body: refusal})
			body := ""
			if example.media != "" {
				body = "{}"
			}
			request := g.writeRequest(token, account, example.method, example.path, fmt.Sprintf("family-%d", index), body)
			before := len(e.olist.writesOf(account))
			for range 2 {
				if res := g.send(request); res.status != http.StatusBadRequest || res.body != refusal {
					t.Fatalf("%s %s returned %d %s", example.method, example.path, res.status, res.body)
				}
			}
			if len(e.olist.writesOf(account)) != before+1 {
				t.Fatal("replay resent the write")
			}
		})
	}
}

func TestMirrorMultipartMutationReplay(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/extratos-bancarios", account))
	g := e.start()
	g.authorize(account)
	const fixture = "FICTIONAL STATEMENT"
	e.olist.replyToWrite(http.MethodPost, "/extratos-bancarios", writeReply{status: http.StatusOK, body: `{"id":17}`, check: func(r *http.Request) {
		f, _, err := r.FormFile("extratoBancario")
		if err != nil {
			t.Errorf("parse multipart file: %v", err)
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil || string(data) != fixture || r.FormValue("idConta") != "4" {
			t.Error("multipart contents differ from the fixture")
		}
	}})
	e.olist.reply("/extratos-bancarios/17", `{"id":17}`)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("extratoBancario", "extratoBancario")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, fixture); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(form.WriteField("idConta", "4"), form.Close()); err != nil {
		t.Fatal(err)
	}
	request := g.writeRequest(token, account, http.MethodPost, "/extratos-bancarios", "multipart-fixture", body.String())
	request.header["Content-Type"] = form.FormDataContentType()
	for range 2 {
		if res := g.send(request); res.status != http.StatusOK {
			t.Fatalf("upload = %d %s", res.status, res.body)
		}
	}
	if got := len(e.olist.writesOf(account)); got != 1 {
		t.Fatalf("got %d upload calls, want one", got)
	}
}

func TestMirrorCRMChildReadBack(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	const action = "/crm/assuntos/1/acoes/2"
	const annotation = "/crm/assuntos/1/anotacoes/3"
	token := e.writer([]string{account}, writeGrant(http.MethodDelete, action, account), writeGrant(http.MethodPut, annotation, account))
	g := e.start()
	g.authorize(account)
	ctx := t.Context()
	_, err := e.pool.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',0),($1,2,'{}',0)`, e.ids[account])
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.pool.Exec(ctx, `INSERT INTO replica.crm_actions (account_id,olist_id,crm_subject_id,raw,revision)
 SELECT account_id,2,id,'{}',0 FROM replica.crm_subjects WHERE account_id=$1 AND olist_id=2`, e.ids[account])
	if err != nil {
		t.Fatal(err)
	}
	e.olist.reply("/crm/assuntos/1", `{"id":1,"assunto":"Fictional subject"}`)
	e.olist.replyToWrite(http.MethodDelete, action, writeReply{status: http.StatusNoContent})
	e.olist.replyToWrite(http.MethodGet, action, writeReply{status: http.StatusNotFound})
	deleteAction := func(key string) {
		t.Helper()
		if res := g.send(g.writeRequest(token, account, http.MethodDelete, action, key, "")); res.status != http.StatusNoContent {
			t.Fatalf("child delete returned %d %s", res.status, res.body)
		}
	}
	var deleted bool
	checkDeleted := func(want bool) {
		t.Helper()
		err := e.pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.crm_actions WHERE account_id=$1 AND olist_id=2`, e.ids[account]).Scan(&deleted)
		if err != nil || deleted != want {
			t.Fatalf("child tombstone = %t, %v, want %t", deleted, err, want)
		}
	}
	deleteAction("delete-wrong-parent")
	checkDeleted(false)
	_, err = e.pool.Exec(ctx, `UPDATE replica.crm_actions AS a SET crm_subject_id=s.id FROM replica.crm_subjects AS s
 WHERE a.account_id=$1 AND a.olist_id=2 AND s.account_id=a.account_id AND s.olist_id=1`, e.ids[account])
	if err != nil {
		t.Fatal(err)
	}
	deleteAction("delete-correct-parent")
	checkDeleted(true)

	e.olist.replyToWrite(http.MethodPut, annotation, writeReply{status: http.StatusNoContent})
	e.olist.replyToWrite(http.MethodGet, "/crm/assuntos/1/anotacoes", writeReply{status: http.StatusOK,
		body: `{"itens":[{"id":3,"anotacao":"Updated"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, check: func(r *http.Request) {
			if r.URL.RawQuery != "limit=100&offset=0" {
				t.Errorf("parent page query = %q", r.URL.RawQuery)
			}
		}})
	if res := g.send(g.writeRequest(token, account, http.MethodPut, annotation, "update-annotation", `{"anotacao":"Updated"}`)); res.status != http.StatusNoContent {
		t.Fatalf("child update returned %d %s", res.status, res.body)
	}
	var text string
	if err := e.pool.QueryRow(ctx, `SELECT annotation FROM replica.crm_annotations WHERE account_id=$1 AND olist_id=3`, e.ids[account]).Scan(&text); err != nil || text != "Updated" {
		t.Fatalf("annotation = %q, %v", text, err)
	}
}

func TestMirrorWriteTimeoutAndTooEarlyAreUncertain(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	const path = "/pedidos"
	token := e.writer([]string{account}, writeGrant(http.MethodPost, path, account))
	g := e.start()
	g.authorize(account)
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			e.olist.replyToWrite(http.MethodPost, path, writeReply{status: status, body: `{"mensagem":"Fictional refusal"}`})
			request := g.writeRequest(token, account, http.MethodPost, path, fmt.Sprint("status-", status), `{}`)
			before := len(e.olist.writesOf(account))
			for range 2 {
				res := g.send(request)
				if status == http.StatusTooManyRequests {
					if res.status != status || res.body != `{"mensagem":"Fictional refusal"}` {
						t.Fatalf("definite refusal = %d %s", res.status, res.body)
					}
				} else {
					e.assertError(res, http.StatusConflict, "write_uncertain")
				}
			}
			if got := len(e.olist.writesOf(account)) - before; got != 1 {
				t.Fatalf("got %d sends, want one", got)
			}
		})
	}
}
