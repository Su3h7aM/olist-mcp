//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func mirrorParity(t *testing.T, e *env, g *instance, listPath string, serve func(http.ResponseWriter, *http.Request, string) bool) func(string, string, string, string, int) any {
	direct := func(account, path string) (int, any) {
		t.Helper()
		reply := httptest.NewRecorder()
		if !serve(reply, httptest.NewRequest(http.MethodGet, path, nil), account) {
			t.Fatalf("fixture has no %s", path)
		}
		if reply.Code != http.StatusOK {
			return reply.Code, reply.Body.String()
		}
		var body any
		if err := json.Unmarshal(reply.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		switch result := body.(type) {
		case []any:
			for _, item := range result {
				item.(map[string]any)["conta"] = account
			}
		case map[string]any:
			if items, ok := result["itens"].([]any); ok && strings.SplitN(path, "?", 2)[0] == listPath {
				for _, item := range items {
					item.(map[string]any)["conta"] = account
				}
			} else {
				result["conta"] = account
			}
		}
		return reply.Code, body
	}
	return func(token, account, path, upstream string, calls int) any {
		t.Helper()
		status, want := direct(account, upstream)
		before := e.olist.callCount()
		got := g.getAs(token, account, path)
		if got.status != status {
			t.Fatalf("%s status %d, want %d", path, got.status, status)
		}
		if cache := got.header.Get("Cache-Control"); cache != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, cache)
		}
		if used := e.olist.callCount() - before; used != calls {
			t.Fatalf("%s used %d upstream reads, want %d", path, used, calls)
		}
		if status != http.StatusOK {
			if got.body != want {
				t.Fatalf("%s body %q, want %q", path, got.body, want)
			}
			return nil
		}
		var body any
		if err := json.Unmarshal([]byte(got.body), &body); err != nil || !reflect.DeepEqual(body, want) {
			t.Fatalf("%s returned %s, want %+v (%v)", path, got.body, want, err)
		}
		return body
	}
}
