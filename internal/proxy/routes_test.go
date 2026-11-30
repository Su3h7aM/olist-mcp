package proxy

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestAllowlist(t *testing.T) {
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	count := 0
	for _, op := range catalog.Operations() {
		if op.Method != http.MethodGet || !op.JSON {
			continue
		}
		count++
		path := parameter.ReplaceAllString(op.Path, "123")
		found, ok := catalog.Find(http.MethodGet, path)
		if !ok || parameter.ReplaceAllString(found.Path, "123") != path {
			t.Errorf("path %s does not match %s", path, op.Path)
		}
	}
	if count != 88 {
		t.Errorf("got %d JSON GET operations, want 88", count)
	}
}

func TestBodylessWriteRejectsBody(t *testing.T) {
	op, ok := catalog.Find(http.MethodDelete, "/orcamentos/1")
	if !ok || !op.MirrorWrite() {
		t.Fatal("missing quote delete")
	}
	for _, length := range []int64{2, -1} {
		r := httptest.NewRequest(http.MethodDelete, "/v1/orcamentos/1", strings.NewReader("{}"))
		r.ContentLength = length
		r.Header.Set("Content-Type", "application/json")
		_, failure := writeBody(r, make(http.Header), op)
		if failure == nil || failure.status != http.StatusBadRequest {
			t.Fatalf("body at length %d received %v, want 400", length, failure)
		}
	}
}
