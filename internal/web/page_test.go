package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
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
	for _, target := range []string{"/operator/assets", "/operator/assets/", "/operator/assets/missing/", "/operator/assets/dashboard.css/", "/operator/assets/theme.js", "/operator/assets/form.js", "/operator/assets/copy.js"} {
		if res := get(target); res.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, res.Code)
		}
	}
}

func TestNativeThemeForm(t *testing.T) {
	_, users := testUsers(t)
	handler := New(Options{Base: "/operator", Secure: true, Users: users})
	for _, test := range []struct {
		page, action, next, wantLocation string
		status                           int
	}{
		{"/operator/login?next=%2Foperator%2Fcredentials", "/operator/theme?from=login", "/operator/credentials", "/operator/login?next=%2Foperator%2Fcredentials", http.StatusOK},
		{"/operator/missing?test=1", "/operator/theme", "/operator/missing?test=1", "/operator/missing?test=1", http.StatusNotFound},
	} {
		t.Run(test.page, func(t *testing.T) {
			page := sendForm(handler, http.MethodGet, test.page, nil)
			cookie := cookieNamed(page.Result(), "login")
			if page.Code != test.status || cookie == nil || strings.Contains(page.Header().Get("Content-Security-Policy"), "unsafe-eval") {
				t.Fatalf("native theme page: status %d, CSP %q", page.Code, page.Header().Get("Content-Security-Policy"))
			}
			mustContain(t, "native theme form", page.Body.String(), `method="post" action="`+test.action+`"`, `form="theme-form" name="theme"`, `value="`+test.next+`"`)
			mustNotContain(t, "strict CSP page", page.Body.String(), "<script")

			form := url.Values{"theme": {"dark"}, "next": {test.next}}
			if res := sendForm(handler, http.MethodPost, test.action, form, cookie); res.Code != http.StatusForbidden {
				t.Fatalf("theme without CSRF token = %d", res.Code)
			}
			form.Set("csrf", cookie.Value)
			res := sendForm(handler, http.MethodPost, test.action, form, cookie)
			theme := cookieNamed(res.Result(), components.ThemeCookie)
			if res.Code != http.StatusSeeOther || res.Header().Get("Location") != test.wantLocation || theme == nil ||
				theme.Value != "dark" || theme.MaxAge != components.ThemeMaxAge || !theme.Secure || theme.Path != "/" || theme.SameSite != http.SameSiteLaxMode {
				t.Fatalf("save theme: status %d, location %q, theme cookie %v", res.Code, res.Header().Get("Location"), theme)
			}
			form.Set("theme", "system")
			form.Set("next", "//example.invalid")
			res = sendForm(handler, http.MethodPost, test.action, form, cookie)
			theme = cookieNamed(res.Result(), components.ThemeCookie)
			if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/operator/") || theme == nil || theme.MaxAge != -1 {
				t.Fatalf("reset theme: status %d, location %q, theme cookie %v", res.Code, res.Header().Get("Location"), theme)
			}
			form.Set("theme", "unknown")
			if res := sendForm(handler, http.MethodPost, test.action, form, cookie); res.Code != http.StatusBadRequest || cookieNamed(res.Result(), components.ThemeCookie) != nil {
				t.Fatalf("unknown theme: status %d", res.Code)
			}
		})
	}
}
