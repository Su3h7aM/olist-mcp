package olist

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "fake-access-token-0001"

func newClient(t *testing.T, cfg Config) *Client {
	t.Helper()
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.MaxResponseBytes == 0 {
		cfg.MaxResponseBytes = 1 << 10
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func get(c *Client, path string) (*Response, error) {
	return c.Get(context.Background(), Request{Path: path, Token: testToken})
}

func TestNewRejectsBadConfig(t *testing.T) {
	valid := Config{BaseURL: "https://example.test/v3", Timeout: time.Second, MaxResponseBytes: 1}
	for name, change := range map[string]func(*Config){
		"no URL":           func(c *Config) { c.BaseURL = "" },
		"relative URL":     func(c *Config) { c.BaseURL = "/v3" },
		"other scheme":     func(c *Config) { c.BaseURL = "ftp://example.test" },
		"credentials":      func(c *Config) { c.BaseURL = "https://user@example.test" },
		"no timeout":       func(c *Config) { c.Timeout = 0 },
		"no response size": func(c *Config) { c.MaxResponseBytes = 0 },
	} {
		cfg := valid
		change(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: New accepted %+v", name, cfg)
		}
	}
}

func TestGetSendsRequest(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/public-api/v3/pedidos/7" || r.URL.RawQuery != "nome=a%20b&limit=1" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"mensagem":"x"}`)
	})
	c := newClient(t, Config{BaseURL: s.URL + "/public-api/v3/"})
	header := http.Header{"Accept": {"application/json"}, "Authorization": {"Bearer other"}}
	res, err := c.Get(context.Background(), Request{
		Path: "/pedidos/7", RawQuery: "nome=a%20b&limit=1", Header: header, Token: testToken,
	})
	if err != nil || res.Status != http.StatusNotFound || string(res.Body) != `{"mensagem":"x"}` {
		t.Fatalf("Get = %+v, %v", res, err)
	}
	if header.Get("Authorization") != "Bearer other" {
		t.Error("Get changed the headers of the caller")
	}
}

func TestGetRejectsBadRequest(t *testing.T) {
	c := newClient(t, Config{BaseURL: "http://example.test"})
	for name, r := range map[string]Request{
		"relative path": {Path: "pedidos", Token: testToken},
		"absolute URL":  {Path: "http://other.test/", Token: testToken},
		"bad escape":    {Path: "/%zz", Token: testToken},
		"no token":      {Path: "/pedidos"},
	} {
		if res, err := c.Get(context.Background(), r); err == nil || res != nil {
			t.Errorf("%s: Get = %+v, %v", name, res, err)
		}
	}
}

func TestGetKeepsTheConfiguredHost(t *testing.T) {
	var path atomic.Value
	s := serve(t, func(_ http.ResponseWriter, r *http.Request) { path.Store(r.URL.Path) })
	c := newClient(t, Config{BaseURL: s.URL})
	if _, err := get(c, "//other.test/x"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := path.Load(); got != "//other.test/x" {
		t.Errorf("path = %v", got)
	}
}

func TestGetDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Bool
	other := serve(t, func(http.ResponseWriter, *http.Request) { followed.Store(true) })
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	})
	res, err := get(newClient(t, Config{BaseURL: s.URL}), "/info")
	if err != nil || res.Status != http.StatusFound {
		t.Fatalf("Get = %+v, %v", res, err)
	}
	if followed.Load() {
		t.Error("the client followed the redirect")
	}
}

func TestGetLimitsResponseSize(t *testing.T) {
	for size, want := range map[int]error{16: nil, 17: ErrTooLarge} {
		s := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, strings.Repeat("a", size))
		})
		res, err := get(newClient(t, Config{BaseURL: s.URL, MaxResponseBytes: 16}), "/info")
		if !errors.Is(err, want) || res == nil || res.Status != http.StatusOK {
			t.Errorf("size %d: Get = %+v, %v, want %v", size, res, err, want)
		}
		if err != nil && res.Body != nil {
			t.Errorf("size %d: partial body returned", size)
		}
	}
}

func TestGetTruncatedBody(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "short")
	})
	res, err := get(newClient(t, Config{BaseURL: s.URL}), "/info")
	if !errors.Is(err, ErrTransport) || res == nil || res.Body != nil {
		t.Errorf("Get = %+v, %v, want ErrTransport with no body", res, err)
	}
}

func TestGetFailures(t *testing.T) {
	hang := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for name, tc := range map[string]struct {
		ctx     context.Context
		baseURL string
		want    error
	}{
		"timeout":  {context.Background(), hang.URL, ErrTimeout},
		"refused":  {context.Background(), closed.URL, ErrTransport},
		"canceled": {canceled, hang.URL, context.Canceled},
	} {
		c := newClient(t, Config{BaseURL: tc.baseURL, Timeout: 50 * time.Millisecond})
		_, err := c.Get(tc.ctx, Request{Path: "/info", RawQuery: "cpfCnpj=00000000000", Token: testToken})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
			continue
		}
		for _, secret := range []string{testToken, "cpfCnpj", "00000000000"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: error %q contains %q", name, err, secret)
			}
		}
	}
}
