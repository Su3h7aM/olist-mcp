package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	mustNotContain(t, "navigation", body, "<!doctype html>", "<html", "<header", "data-theme-choice", "<script", `id="problem"`, "datastar=")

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

func TestNavigationWithoutASessionAsksToSignIn(t *testing.T) {
	f := newCredentialsFixture(t)
	body := navigate(f.handler, "/operator/credentials", navPage, nil).Body.String()
	mustContain(t, "expired navigation", body, "datastar-patch-signals", `"goto":"/operator/login"`)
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
	for _, pattern := range []string{"*.go", "*.templ", "components/*.go", "components/*.templ"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") || strings.HasSuffix(file, "_templ.go") || file == "forms.go" {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if methods.Match(source) {
				t.Errorf("%s writes a state-changing action: use post in forms.go", file)
			}
		}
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
