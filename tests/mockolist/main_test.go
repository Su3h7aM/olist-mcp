package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, path, auth string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

func TestSameIDsReturnDifferentAccountData(t *testing.T) {
	h := newServer()
	auth := "Bearer " + token
	_, a := get(t, h, "/empresa_01/pedidos/1", auth)
	_, b := get(t, h, "/empresa_02/pedidos/1", auth)
	if a == b {
		t.Fatalf("accounts returned the same body: %s", a)
	}
}

func TestRejectsMissingToken(t *testing.T) {
	code, _ := get(t, newServer(), "/empresa_01/pedidos", "")
	if code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", code)
	}
}

func TestCountsUpstreamCalls(t *testing.T) {
	h := newServer()
	auth := "Bearer " + token
	get(t, h, "/empresa_01/pedidos", auth)
	get(t, h, "/empresa_01/pedidos", auth)
	_, stats := get(t, h, "/_stats", "")
	if want := `"empresa_01 /empresa_01/pedidos":2`; !strings.Contains(stats, want) {
		t.Fatalf("stats = %s, want to contain %s", stats, want)
	}
}

func TestUnknownAccountIsNotFound(t *testing.T) {
	code, _ := get(t, newServer(), "/empresa_99/pedidos", "Bearer "+token)
	if code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", code)
	}
}
