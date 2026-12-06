package olist

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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
