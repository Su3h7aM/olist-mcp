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
