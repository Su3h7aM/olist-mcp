package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestAccountResolution(t *testing.T) {
	secret := errors.New("database says " + tokenPrefix)
	for name, tc := range map[string]struct {
		slug   string
		lookup error
		want   failure
	}{
		"unknown":                  {"empresa_99", nil, errNoAccount},
		"pending":                  {"empresa_02", nil, errAccountInactive},
		"reauthorization required": {"empresa_03", nil, errAccountInactive},
		"disabled":                 {"empresa_04", nil, errAccountInactive},
		"lookup failure":           {"empresa_01", secret, errAccountLookup},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			h.accounts.err = tc.lookup
			assertError(t, get(t, h.handler(t), "/v1/pedidos?contas="+tc.slug), tc.want)
			if h.upstream.calls() != 0 || h.tokens.calls != 0 {
				t.Error("the request reached the tokens or the upstream")
			}
		})
	}
}

func TestPassThrough(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusNotFound} {
		const body = "{\"itens\": [ ]}\n"
		h := newHarness(reply{status: status, body: body, headers: []string{
			"Content-Type", "application/json;charset=utf-8",
			"X-RateLimit-Limit", "120",
			"X-RateLimit-Remaining", "119",
			"X-RateLimit-Reset", "30",
			"Set-Cookie", "session=1",
			"Authorization", "Bearer x",
			"Location", "https://other.test",
			"Server", "upstream",
		}})
		w := get(t, h.handler(t), orderURL)
		wantBody := body
		if status == http.StatusOK {
			wantBody = `{"conta":"empresa_01","itens":[]}`
		}
		if w.Code != status || w.Body.String() != wantBody {
			t.Errorf("response = %d %q, want %d %q", w.Code, w.Body, status, wantBody)
		}
		want := http.Header{
			"Content-Type":           {"application/json;charset=utf-8"},
			"X-Ratelimit-Limit":      {"120"},
			"X-Ratelimit-Remaining":  {"119"},
			"X-Ratelimit-Reset":      {"30"},
			"X-Content-Type-Options": {"nosniff"},
		}
		got := w.Result().Header
		if len(got) != len(want) {
			t.Errorf("headers = %v, want %v", got, want)
		}
		for name := range want {
			if got.Get(name) != want.Get(name) {
				t.Errorf("%s = %q, want %q", name, got.Get(name), want.Get(name))
			}
		}
		if h.upstream.calls() != 1 {
			t.Errorf("status %d: calls = %d, want 1", status, h.upstream.calls())
		}
	}
}

func TestNoGuessedContentType(t *testing.T) {
	h := newHarness(reply{status: http.StatusOK, body: "{}"})
	if got := get(t, h.handler(t), orderURL).Result().Header.Get("Content-Type"); got != "" {
		t.Errorf("Content-Type = %q, want none", got)
	}
}

func TestUpstreamOutcomes(t *testing.T) {
	ok := reply{status: http.StatusOK, body: "{}"}
	status := func(code int, headers ...string) reply { return reply{status: code, headers: headers} }
	unauthorized := status(http.StatusUnauthorized)
	reset := errors.New("connection reset by " + tokenPrefix)

	tests := map[string]struct {
		replies    []reply
		want       *failure // nil for success
		calls      int
		rejected   int
		elapsed    time.Duration // with no jitter, the backoffs are 0.5 s and 1 s
		retryAfter string
		passStatus int
	}{
		"success":                  {replies: []reply{ok}, calls: 1},
		"401 then success":         {replies: []reply{unauthorized, ok}, calls: 2, rejected: 1},
		"401 twice":                {replies: []reply{unauthorized}, passStatus: 401, calls: 2, rejected: 1},
		"401 is no failed attempt": {replies: []reply{status(500), unauthorized, status(500), ok}, calls: 4, rejected: 1, elapsed: 1500 * time.Millisecond},
		"403":                      {replies: []reply{status(403)}, passStatus: 403, calls: 1},
		"403 at the limit":         {replies: []reply{status(403, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "7"), ok}, calls: 2, elapsed: 7 * time.Second},
		"429 with Retry-After":     {replies: []reply{status(429, "Retry-After", "5"), ok}, calls: 2, elapsed: 5 * time.Second},
		"429 with reset":           {replies: []reply{status(429, "X-RateLimit-Reset", "9"), ok}, calls: 2, elapsed: 9 * time.Second},
		"429 always":               {replies: []reply{status(429, "Retry-After", "2")}, passStatus: 429, calls: 3, elapsed: 4 * time.Second, retryAfter: "2"},
		"429 past the deadline":    {replies: []reply{status(429, "Retry-After", "3600")}, passStatus: 429, calls: 1, retryAfter: "3600"},
		"500 then success":         {replies: []reply{status(500), status(502), ok}, calls: 3, elapsed: 1500 * time.Millisecond},
		"503 always":               {replies: []reply{status(503)}, passStatus: 503, calls: 3, elapsed: 1500 * time.Millisecond},
		"503 with Retry-After":     {replies: []reply{status(503, "Retry-After", "30"), ok}, calls: 2, elapsed: 30 * time.Second},
		"503 past the deadline":    {replies: []reply{status(503, "Retry-After", "60")}, passStatus: 503, calls: 1, retryAfter: "60"},
		"transport then success":   {replies: []reply{{err: reset}, ok}, calls: 2, elapsed: 500 * time.Millisecond},
		"transport always":         {replies: []reply{{err: reset}}, want: &errUnavailable, calls: 3, elapsed: 1500 * time.Millisecond},
		"timeout then success":     {replies: []reply{{hang: true}, ok}, calls: 2, elapsed: 5500 * time.Millisecond},
		"timeout always":           {replies: []reply{{hang: true}}, want: &errTimeout, calls: 3, elapsed: 16500 * time.Millisecond},
		"redirect":                 {replies: []reply{status(302, "Location", "https://other.test/")}, want: &errBadResponse, calls: 1},
		"redirect with no target":  {replies: []reply{status(304)}, want: &errBadResponse, calls: 1},
		"too large":                {replies: []reply{{status: 200, body: strings.Repeat("a", 1<<10+1)}}, want: &errTooLarge, calls: 1},
		"token in body":            {replies: []reply{{status: 200, body: `{"x":"` + tokenPrefix + `1"}`}}, want: &errBadResponse, calls: 1},
		"token in header":          {replies: []reply{status(200, "Content-Type", tokenPrefix+"1")}, want: &errBadResponse, calls: 1},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(tc.replies...)
				handler := h.handler(t)
				start := time.Now()
				w := get(t, handler, orderURL)

				if tc.passStatus != 0 {
					if w.Code != tc.passStatus || w.Body.String() != tc.replies[0].body {
						t.Errorf("response = %d %q, want ERP response %d", w.Code, w.Body, tc.passStatus)
					}
				} else if tc.want != nil {
					assertError(t, w, *tc.want)
				} else if w.Code != http.StatusOK || w.Body.String() != `{"conta":"empresa_01"}` {
					t.Errorf("response = %d %q, want success", w.Code, w.Body)
				}
				if got := h.upstream.calls(); got != tc.calls {
					t.Errorf("calls = %d, want %d", got, tc.calls)
				}
				if got := len(h.tokens.rejected); got != tc.rejected {
					t.Errorf("rejected tokens = %d, want %d", got, tc.rejected)
				}
				if got := time.Since(start); got != tc.elapsed {
					t.Errorf("elapsed = %s, want %s", got, tc.elapsed)
				}
				if got := w.Header().Get("Retry-After"); got != tc.retryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tc.retryAfter)
				}
			})
		})
	}
}

func TestRetryUsesTheNewToken(t *testing.T) {
	h := newHarness(reply{status: 401}, reply{status: 200})
	get(t, h.handler(t), ordersURL)
	first, second := tokenPrefix+"1", tokenPrefix+"2"
	if got := h.upstream.sentTokens(); !slices.Equal(got, []string{first, second}) {
		t.Errorf("sent tokens = %v", got)
	}
	if !slices.Equal(h.tokens.rejected, []string{first}) {
		t.Errorf("rejected tokens = %v", h.tokens.rejected)
	}
}

func TestTokenFailures(t *testing.T) {
	other := errors.New("refresh failed for " + tokenPrefix)
	for name, tc := range map[string]struct {
		tokenErr, rejectedErr error
		want                  failure
		calls                 int
	}{
		"not authorized":                {tokenErr: ErrNotAuthorized, want: errAccountInactive},
		"unavailable":                   {tokenErr: other, want: errTokenUnavailable},
		"rejection fails":               {rejectedErr: other, want: errTokenUnavailable, calls: 1},
		"rejection needs authorization": {rejectedErr: ErrNotAuthorized, want: errAccountInactive, calls: 1},
		"provider fails for the moment": {tokenErr: fmt.Errorf("refresh: %w", ErrTemporary), want: errUnavailable},
		"rejection cannot refresh now":  {rejectedErr: ErrTemporary, want: errUnavailable, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			const rejectedBody = `{"mensagem":"authorization rejected"}`
			h := newHarness(reply{status: 401, body: rejectedBody})
			h.tokens.tokenErr, h.tokens.rejectedErr = tc.tokenErr, tc.rejectedErr
			res := get(t, h.handler(t), ordersURL)
			if tc.rejectedErr == nil {
				assertError(t, res, tc.want)
			} else if res.Code != http.StatusUnauthorized || res.Body.String() != rejectedBody {
				t.Fatalf("ERP authorization error = %d %s", res.Code, res.Body)
			}
			if got := h.upstream.calls(); got != tc.calls {
				t.Errorf("calls = %d, want %d", got, tc.calls)
			}
		})
	}
}

func TestEveryAttemptUsesBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(reply{status: 503})
		h.budget.DefaultReadPercent, h.budget.Burst = 2, 2
		h.options.Timeout = 30 * time.Second
		start := time.Now()
		w := get(t, h.handler(t), ordersURL)

		// The third attempt needs a token that comes after the deadline.
		assertError(t, w, errRateLimited)
		if got := h.upstream.calls(); got != 2 {
			t.Errorf("calls = %d, want 2", got)
		}
		if got := w.Header().Get("Retry-After"); got != "99" {
			t.Errorf("Retry-After = %q, want 99", got)
		}
		if got := time.Since(start); got != 1500*time.Millisecond {
			t.Errorf("elapsed = %s", got)
		}
	})
}

func TestBlockedAccountDoesNotBlockOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(reply{status: 429, headers: []string{"Retry-After", "90"}}, reply{status: 200})
		handler := h.handler(t)
		if res := get(t, handler, ordersURL); res.Code != http.StatusTooManyRequests || res.Header().Get("Retry-After") != "90" {
			t.Fatalf("ERP response = %d with Retry-After %q", res.Code, res.Header().Get("Retry-After"))
		}

		// The next request fails at once, with no upstream call.
		assertError(t, get(t, handler, ordersURL), errRateLimited)
		if got := h.upstream.calls(); got != 1 {
			t.Errorf("calls = %d, want 1", got)
		}
	})
}

func TestNoSlotInUseDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backoff := reply{status: 503, headers: []string{"Retry-After", "10"}}
		ok := reply{status: http.StatusOK, body: "{}"}
		h := newHarness(backoff, backoff, ok, ok, ok)
		h.budget.MaxConcurrent = 2
		handler := h.handler(t)
		start := time.Now()
		backingOff := make(chan int, h.budget.MaxConcurrent)
		for range cap(backingOff) {
			go func() { backingOff <- get(t, handler, orderURL).Code }()
			synctest.Wait()
		}

		if w := get(t, handler, orderURL); w.Code != http.StatusOK || time.Since(start) != 0 {
			t.Errorf("request during backoff = %d after %s", w.Code, time.Since(start))
		}
		for range cap(backingOff) {
			if code := <-backingOff; code != http.StatusOK {
				t.Errorf("retried request = %d", code)
			}
		}
	})
}

func TestEndOfCallerRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		reply       reply
		cancelAfter time.Duration // zero keeps the caller
		timeout     time.Duration
		want        failure
		elapsed     time.Duration
	}{
		"canceled during a call":    {reply{hang: true}, time.Second, time.Minute, errCanceled, time.Second},
		"canceled during a backoff": {reply{status: 503, headers: []string{"Retry-After", "30"}}, time.Second, time.Minute, errCanceled, time.Second},
		"gateway deadline":          {reply{hang: true}, 0, 2 * time.Second, errTimeout, 2 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(tc.reply)
				h.options.Timeout = tc.timeout
				handler := h.handler(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancelAfter > 0 {
					time.AfterFunc(tc.cancelAfter, cancel)
				}
				start := time.Now()
				w := serve(t, handler, httptest.NewRequestWithContext(ctx, http.MethodGet, ordersURL, nil))
				assertError(t, w, tc.want)
				if got := time.Since(start); got != tc.elapsed || h.upstream.calls() != 1 {
					t.Errorf("elapsed = %s, calls = %d", got, h.upstream.calls())
				}
			})
		})
	}
}

func TestLogsNothingSecret(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(io.Discard)
	})
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(reply{status: 401}, reply{err: errors.New(tokenPrefix)}, reply{status: 500, body: tokenPrefix}, reply{status: 200})
		get(t, h.handler(t), ordersURL)
	})
	if strings.Contains(logs.String(), tokenPrefix) {
		t.Errorf("a log holds a token: %s", &logs)
	}
}

// TestOverHTTP runs the handler between two real servers.
func TestOverHTTP(t *testing.T) {
	var followed bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer other.Close()
	olistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
	}))
	defer olistServer.Close()

	h := newHarness()
	h.client.BaseURL, h.client.Transport = olistServer.URL, nil
	next := h.handler(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(WithCredential(r.Context(), defaultTestCredential)))
	}))
	defer gateway.Close()

	for path, want := range map[string]int{"estoque/5": http.StatusOK, "info": http.StatusBadGateway} {
		res, err := gateway.Client().Get(gateway.URL + PathPrefix + path + "?contas=empresa_01")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != want {
			t.Errorf("%s: response = %d %q, %v, want %d", path, res.StatusCode, body, err, want)
		}
		if want == http.StatusOK && string(body) != `{"conta":"empresa_01","path":"/estoque/5"}` {
			t.Errorf("%s: body = %q", path, body)
		}
		if res.Header.Get("Location") != "" {
			t.Errorf("%s: Location reached the caller", path)
		}
	}
	if followed {
		t.Error("the gateway followed a redirect")
	}
}

func TestDefaultJitter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(reply{status: 500}, reply{status: 200})
		h.options.Jitter = nil
		start := time.Now()
		get(t, h.handler(t), ordersURL)
		if got := time.Since(start); got < 500*time.Millisecond || got >= time.Second {
			t.Errorf("backoff = %s", got)
		}
	})
}

func TestNewRejectsBadOptions(t *testing.T) {
	valid := newHarness().complete(t)
	if _, err := New(valid); err != nil {
		t.Fatalf("New: %v", err)
	}
	for name, change := range map[string]func(*Options){
		"no accounts":        func(o *Options) { o.Accounts = nil },
		"no tokens":          func(o *Options) { o.Tokens = nil },
		"no client":          func(o *Options) { o.Client = nil },
		"no budgets":         func(o *Options) { o.Budgets = nil },
		"no timeout":         func(o *Options) { o.Timeout = 0 },
		"no attempts":        func(o *Options) { o.Retry.Attempts = 0 },
		"no delay":           func(o *Options) { o.Retry.BaseDelay = 0 },
		"maximum below base": func(o *Options) { o.Retry.MaxDelay = time.Millisecond },
	} {
		options := valid
		change(&options)
		if _, err := New(options); err == nil {
			t.Errorf("%s: New accepted the options", name)
		}
	}
}

func TestCategoryTreeMirror(t *testing.T) {
	const root = `{"id":1,"descricao":"Root","filhas":[{"id":2}]}`
	const tagged = `{"conta":"empresa_01","descricao":"Root","filhas":[{"id":2}],"id":1}`
	for _, test := range []struct{ body, want string }{
		{root, tagged},
		{"[" + root + "]", "[" + tagged + "]"},
		{`[]`, `[]`},
	} {
		h := newHarness(reply{status: http.StatusOK, body: test.body})
		w := get(t, h.handler(t), "/v1/categorias/todas?contas=empresa_01")
		if w.Code != http.StatusOK || w.Body.String() != test.want {
			t.Errorf("mirror category tree: status %d, body %q, want %q", w.Code, w.Body.String(), test.want)
		}
	}
}
