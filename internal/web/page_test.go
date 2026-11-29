package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/web/components"
)

// The first byte of a page carries the theme, so the browser never paints the
// other one while it waits for the stylesheet or a script.
func TestPageArrivesInItsTheme(t *testing.T) {
	_, users := testUsers(t)
	handler := New(Options{Base: "/operator", Users: users})
	for cookie, want := range map[string][]string{
		"":       {`data-theme="system"`, `content="light dark"`},
		"dark":   {`data-theme="dark"`, `content="dark"`},
		"light":  {`data-theme="light"`, `content="light"`},
		"purple": {`data-theme="system"`, `content="light dark"`},
	} {
		var cookies []*http.Cookie
		if cookie != "" {
			cookies = append(cookies, &http.Cookie{Name: components.ThemeCookie, Value: cookie})
		}
		body := sendForm(handler, http.MethodGet, "/operator/login", nil, cookies...).Body.String()
		chosen := cookie
		if cookie == "" || cookie == "purple" {
			chosen = "system"
		}
		mustContain(t, "theme "+cookie, body, append(want, `data-theme-choice="`+chosen+`" aria-pressed="true"`)...)
	}
}

func TestAssetCaching(t *testing.T) {
	handler := New(Options{Base: "/operator"})
	get := func(target string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, target, nil))
		return res
	}
	current := assetURL("/operator", "dashboard.css")
	if !regexp.MustCompile(`^/operator/assets/dashboard\.css\?v=[0-9a-f]{16}$`).MatchString(current) {
		t.Fatalf("asset address = %q", current)
	}
	for target, want := range map[string]string{
		current:                          "private, max-age=31536000, immutable",
		"/operator/assets/dashboard.css": "no-store",
		"/operator/assets/dashboard.css?v=00000000": "no-store",
	} {
		res := get(target)
		if res.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", target, res.Code)
		}
		if got := res.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control = %q, want %q", target, got, want)
		}
		if got := res.Header().Get("CDN-Cache-Control"); got != "no-store" {
			t.Errorf("%s: CDN-Cache-Control = %q", target, got)
		}
	}
	for _, target := range []string{"/operator/assets", "/operator/assets/", "/operator/assets/missing/", "/operator/assets/dashboard.css/"} {
		if res := get(target); res.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, res.Code)
		}
	}
}
