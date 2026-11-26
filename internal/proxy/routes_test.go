package proxy

import (
	"net/http"
	"regexp"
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
