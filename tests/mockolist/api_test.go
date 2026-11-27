package mockolist

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func get(t *testing.T, s *Server, path, client string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, s.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if client != "" {
		req.Header.Set("Authorization", "Bearer "+AccessToken(client))
	}
	res, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func newServer(t *testing.T) *Server {
	t.Helper()
	s := New("http://127.0.0.1/callback")
	t.Cleanup(s.Close)
	return s
}

func TestSameIDsReturnDifferentAccountData(t *testing.T) {
	s := newServer(t)
	for _, path := range []string{"/pedidos", "/pedidos/1", "/contatos", "/contatos/1", "/produtos", "/produtos/1", "/estoque/1"} {
		statusA, a := get(t, s, path, "one")
		statusB, b := get(t, s, path, "two")
		if statusA != http.StatusOK || statusB != http.StatusOK || a == b || !strings.Contains(a, "one") || !strings.Contains(b, "two") {
			t.Errorf("%s: %d %s / %d %s", path, statusA, a, statusB, b)
		}
	}
}

func TestListPaginates(t *testing.T) {
	_, body := get(t, newServer(t), "/pedidos?limit=1&offset=1", "one")
	if want := `"paginacao":{"limit":1,"offset":1,"total":2}`; !strings.Contains(body, want) || strings.Contains(body, `"id":1`) {
		t.Errorf("body = %s", body)
	}
}

func TestRefusals(t *testing.T) {
	s := newServer(t)
	if status, _ := get(t, s, "/pedidos", ""); status != http.StatusUnauthorized {
		t.Errorf("no token: %d", status)
	}
	if status, _ := get(t, s, "/pedidos/99", "one"); status != http.StatusNotFound {
		t.Errorf("unknown ID: %d", status)
	}
	res, err := s.Client().Post(s.URL+"/pedidos", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("write: %d", res.StatusCode)
	}
}

func TestRecordsAPICallsOnly(t *testing.T) {
	s := newServer(t)
	get(t, s, "/pedidos?limit=1", "one")
	get(t, s, "/auth", "")
	want := []Call{{Client: "one", Method: http.MethodGet, Path: "/pedidos", Query: "limit=1"}}
	if calls := s.Calls(); !slices.Equal(calls, want) {
		t.Errorf("calls = %+v", calls)
	}
}
