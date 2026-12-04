package proxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

func TestWriteBodyLimit(t *testing.T) {
	op, ok := catalog.Find(http.MethodPost, "/orcamentos")
	if !ok {
		t.Fatal("missing quote creation operation")
	}
	for _, tc := range []struct {
		size     int
		declared bool
		code     string
	}{
		{writes.MaxBodyBytes, true, ""},
		{writes.MaxBodyBytes, false, ""},
		{writes.MaxBodyBytes + 1, true, errWriteBodySize.code},
		{writes.MaxBodyBytes + 1, false, errWriteBodySize.code},
	} {
		const prefix, suffix = `{"observacao":"`, `"}`
		body := prefix + strings.Repeat("x", tc.size-len(prefix)-len(suffix)) + suffix
		r := httptest.NewRequest(op.Method, "/v1/orcamentos", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if !tc.declared {
			r.ContentLength = -1
		}
		got, refusal := writeBody(r, r.Header, op)
		code := ""
		if refusal != nil {
			code = refusal.code
		}
		if code != tc.code || tc.code == "" && len(got) != tc.size {
			t.Errorf("size %d, declared %t: read %d bytes, refusal %q", tc.size, tc.declared, len(got), code)
		}
	}
}
