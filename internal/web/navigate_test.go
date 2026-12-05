package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// navigate asks an address as the body of a page does.
func navigate(handler http.Handler, address, mode string, session *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, address, nil)
	req.Header.Set("Datastar-Request", "true")
	req.Header.Set(navHeader, mode)
	if session != nil {
		req.AddCookie(session)
	}
	return serve(handler, req)
}

func TestNavigationPatchesOnlyThePage(t *testing.T) {
	f := newCredentialsFixture(t)
	res := navigate(f.handler, "/operator/credentials?datastar=%7B%7D", navPage, f.session)
	if res.Code != http.StatusOK || !strings.HasPrefix(res.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("navigation = %d %q", res.Code, res.Header().Get("Content-Type"))
	}
	body := res.Body.String()
	mustContain(t, "navigation", body,
		`<title id="page-title">Credentials · Olist Gateway</title>`, `<nav id="main-nav"`, `href="/operator/credentials" aria-current="page"`,
		`<div id="page"`, "mode replace", "useViewTransition true", `history.replaceState(history.state`,
		`id="credentials-title" tabindex="-1"`, "credential-row-partner")
	// The document, its header and its scripts stay in the browser.
	mustNotContain(t, "navigation", body, "<!doctype html>", "<html", "<header", "data-theme-choice", "<script", `id="problem"`, `id="discard-changes"`, "datastar=")

	// The same page again is morphed: it keeps its position and its controls.
	body = navigate(f.handler, "/operator/credentials", navRefresh, f.session).Body.String()
	mustContain(t, "refresh", body, `<div id="page"`, "credential-row-partner")
	mustNotContain(t, "refresh", body, "mode replace", "useViewTransition", "history.state?.y")

	// The full page is the same template.
	page := f.get("/credentials", http.StatusOK)
	mustContain(t, "page", page, "<!doctype html>", `<title id="page-title">Credentials · Olist Gateway</title>`, `<div id="page"`,
		`<body class=`, `data-on:click=`, `data-on:popstate__window=`, `data-on:datastar-fetch=`, `data-effect=`, `id="problem"`)
	mustNotContain(t, "page", page, "history.state?.y", "nav.js")
	// The dashboard has no script of its own for navigation (D0060).
	if regexp.MustCompile(`<script[^>]*>`).FindAllString(page, -1) == nil {
		t.Fatal("the page has no script")
	}
	for _, script := range regexp.MustCompile(`<script[^>]*>`).FindAllString(page, -1) {
		if !strings.Contains(script, `src="/operator/assets/`) {
			t.Errorf("inline script %q", script)
		}
	}
}

func TestUnsavedChangesUseTheDashboardDialog(t *testing.T) {
	f := newCredentialsFixture(t)
	page := f.get("/credentials/partner/permissions", http.StatusOK)
	mustContain(t, "discard dialog", page, `<dialog id="discard-changes" aria-labelledby="discard-changes-title" aria-describedby="discard-changes-text"`,
		"Discard changes?", "Keep editing", "Discard changes", `data-on:cancel__capture=`, `data-on:beforeunload__window=`, `data-warn-unsaved`)
	mustNotContain(t, "discard dialog", page, "confirm(")
}

func TestMainNavigationRendersBothLayouts(t *testing.T) {
	fixture := newCredentialsFixture(t)
	for name, body := range map[string]string{
		"document": fixture.get("/credentials", http.StatusOK),
		"patch":    navigate(fixture.handler, "/operator/credentials", navPage, fixture.session).Body.String(),
	} {
		mustContain(t, name, body, `class="main-tabs `, `<details class="main-menu">`, `<span>Credentials</span>`)
		const active = `href="/operator/credentials" aria-current="page"`
		if count := strings.Count(body, active); count != 2 {
			t.Errorf("%s has %d current navigation links, want 2", name, count)
		}
	}
}

func TestNavigationToADetailBringsItsList(t *testing.T) {
	f := newCredentialsFixture(t)
	body := navigate(f.handler, "/operator/credentials/partner", navPage, f.session).Body.String()
	mustContain(t, "detail", body, "credential-row-partner", `<dialog id="detail-dialog"`, `data-back="/operator/credentials"`)

	// The editor is a page of its own when a link outside the dialog asks it.
	body = navigate(f.handler, "/operator/credentials/partner/permissions?account=north", navPage, f.session).Body.String()
	mustContain(t, "editor", body, `id="permissions-form"`, `/operator/credentials/partner/permissions?account=north`)
	mustNotContain(t, "editor", body, "X-Detail-Dialog")
}

func TestNavigationFiltersAndMissingPages(t *testing.T) {
	f := newActivityFixture(t)
	f.activity.add(logEntry(7, "/v1/contas-receber", 200))
	body := navigate(f.handler, "/operator/log?account=north&datastar=%7B%7D", navPage, f.session).Body.String()
	mustContain(t, "log", body, `<div id="page"`, `id="log-title"`, `id="log-results"`, `history.replaceState(history.state`)
	// A page of older requests that a link asks for replaces the page.
	body = navigate(f.handler, "/operator/audit?before=5", navPage, f.session).Body.String()
	mustContain(t, "older audit", body, `<div id="page"`, `id="audit-title"`)

	// A missing page that a browser loads navigates in place too.
	mustContain(t, "missing document", f.get("/nowhere", http.StatusNotFound), `data-on:click=`, "/operator/assets/datastar.js")

	res := navigate(f.handler, "/operator/nowhere", navPage, f.session)
	if res.Code != http.StatusOK {
		t.Fatalf("missing page = %d, want 200 so that Datastar shows it", res.Code)
	}
	mustContain(t, "missing page", res.Body.String(), "Page not found", `<nav id="main-nav"`)
	res = navigate(f.handler, "/operator/log/999", navPage, f.session)
	mustContain(t, "missing request", res.Body.String(), "Page not found", `<div id="page"`)
}

func TestSessionEndAndReturn(t *testing.T) {
	f := newCredentialsFixture(t)
	// A navigation without a session asks the browser to sign in; the body adds
	// the page that it shows.
	body := navigate(f.handler, "/operator/credentials", navPage, nil).Body.String()
	mustContain(t, "expired navigation", body, "datastar-patch-signals", `"goto":"/operator/login"`)

	res := sendForm(f.handler, http.MethodGet, "/operator/log?account=north&period=7d", nil)
	login := res.Header().Get("Location")
	if want := "/operator/login?next=" + url.QueryEscape("/operator/log?account=north&period=7d"); login != want {
		t.Fatalf("sign-in address = %q, want %q", login, want)
	}
	page := sendForm(f.handler, http.MethodGet, login, nil).Body.String()
	mustContain(t, "sign-in", page, `name="next" value="/operator/log?account=north&amp;period=7d"`)
	// A signed-in operator goes straight there.
	res = sendForm(f.handler, http.MethodGet, login, nil, f.session)
	if res.Header().Get("Location") != "/operator/log?account=north&period=7d" {
		t.Fatalf("signed in = %q", res.Header().Get("Location"))
	}
}

func TestReturnPathStaysInTheDashboard(t *testing.T) {
	for base, cases := range map[string]map[string]string{
		"/operator": {
			"/operator/credentials/x?account=a": "/operator/credentials/x?account=a",
			"":                                  "/operator/",
			"https://example.com/operator/":     "/operator/",
			"//example.com/operator/":           "/operator/",
			"/elsewhere":                        "/operator/",
			"/operator/login?next=/operator/":   "/operator/",
			"/operator/logout":                  "/operator/",
			"/operator/log/stream":              "/operator/",
			"/operator/log/live?period=24h":     "/operator/",
			"/operator/accounts/live":           "/operator/",
			"/operator/credentials/live":        "/operator/",
			"/operator/sync/live":               "/operator/",
			"/operator/sync/north/live":         "/operator/",
			"/operator/usage/live?period=7d":    "/operator/",
			"/operator/audit/live?kind=user":    "/operator/",
			"/operator/audit/live/":             "/operator/",
			"/operator/audit/%6cive":            "/operator/",
			"/operator/\\example.com":           "/operator/",
			"/operator/\n//example.com":         "/operator/",
			"/operator/../elsewhere":            "/operator/",
			"/operator/%2e%2e/elsewhere":        "/operator/",
			"/operator/%2E%2E%2Felsewhere":      "/operator/",
		},
		"": {
			"/usage":              "/usage",
			"/usage/live":         "/",
			"//example.com":       "/",
			"/\\example.com":      "/",
			"https://example.com": "/",
			"javascript:alert(1)": "/",
			"/\t/example.com":     "/",
			"/x/../login":         "/",
		},
	} {
		d := dashboard{base: base}
		for address, want := range cases {
			if got := d.returnPath(address); got != want {
				t.Errorf("base %q: returnPath(%q) = %q, want %q", base, address, got, want)
			}
		}
	}
}

// A Datastar action that changes state never retries (D0060).
func TestStateChangingActionsNeverRetry(t *testing.T) {
	for name, action := range map[string]string{"form": postForm("/x"), "dialog": dialogPost("/x")} {
		if !strings.HasPrefix(action, "@post(") || !strings.Contains(action, "retry: 'never'") {
			t.Errorf("%s action %q must be @post with retry 'never'", name, action)
		}
	}
	// Nothing else writes such an action: the helper post is the one place.
	methods := regexp.MustCompile(`@(post|put|patch|delete)\(`)
	err := fs.WalkDir(os.DirFS("."), ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if (!strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, ".templ")) ||
			strings.HasSuffix(file, "_test.go") || strings.HasSuffix(file, "_templ.go") || file == "forms.go" {
			return nil
		}
		source, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if methods.Match(source) {
			t.Errorf("%s writes a state-changing action: use post in forms.go", file)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The rendered pages hold none without it either.
	f := newCredentialsFixture(t)
	for _, address := range []string{"/", "/credentials", "/credentials/partner", "/credentials/add", "/add", "/credentials/partner/permissions?account=north"} {
		page := f.get(address, http.StatusOK)
		for _, action := range methods.FindAllStringIndex(page, -1) {
			end := strings.Index(page[action[0]:], "})")
			if end < 0 || !strings.Contains(page[action[0]:action[0]+end], "retry: &#39;never&#39;") {
				t.Errorf("%s: action without retry 'never': %.120s", address, page[action[0]:])
			}
		}
	}
}
