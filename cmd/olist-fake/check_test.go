package main

import (
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestListRecordShapes(t *testing.T) {
	for _, tc := range []struct {
		body    string
		records int
		ok      bool
	}{
		{`{"itens":[{"id":1,"conta":"empresa_01"}],"paginacao":{"total":1}}`, 1, true},
		{`{"itens":[]}`, 0, true},
		{`[{"id":1,"conta":"empresa_01"},{"id":2,"conta":"empresa_01"}]`, 2, true},
		{`{"id":1,"conta":"empresa_01","filhas":[]}`, 1, true},
		{`{"mensagem":"Fictional"}`, 0, false},
		{`not JSON`, 0, false},
	} {
		records, ok := listRecords([]byte(tc.body))
		if ok != tc.ok || len(records) != tc.records {
			t.Errorf("listRecords(%s) = %+v, %v", tc.body, records, ok)
		}
	}
}

func TestEveryServedWriteIsChecked(t *testing.T) {
	want := 0
	for _, op := range catalog.Operations() {
		if op.MirrorWrite() {
			want++
		}
	}
	writes := expectedWrites()
	if want == 0 || len(writes) != want {
		t.Fatalf("checker covers %d of %d writes", len(writes), want)
	}
	for _, item := range writes {
		if item.name == "" || item.op.Method == http.MethodGet {
			t.Errorf("invalid write check %+v", item.op.ID)
		}
	}
}

func TestRefusalPrintsOnlyTheGatewayCode(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"code":"write_uncertain","message":"private"}}`: "write returned HTTP 409 (write_uncertain)",
		`{"error":{"code":"Private Text 1"}}`:                      "write returned HTTP 409 (an unspecified error)",
		`{"mensagem":"private"}`:                                   "write returned HTTP 409",
	} {
		if got := (gatewayResponse{status: http.StatusConflict, body: []byte(body)}).problem("write").Error(); got != want {
			t.Errorf("problem(%s) = %q, want %q", body, got, want)
		}
	}
}
