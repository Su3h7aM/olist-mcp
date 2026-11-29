//go:build integration

package integration

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
)

func TestDashboardAddDialogs(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	_, session := e.operator()
	csrf := admin.SessionCSRF(session)
	request := func(method, path string, form url.Values, mode string, fragments ...string) string {
		t.Helper()
		if form != nil {
			form.Set("csrf", csrf)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, g.callback+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if mode != "" {
			req.Header.Set("Datastar-Request", "true")
			if mode == "inside" {
				req.Header.Set("X-Detail-Dialog", "1")
			}
		}
		req.AddCookie(&http.Cookie{Name: "gateway_session", Value: session})
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: status=%d read=%v", method, path, res.StatusCode, err)
		}
		if stream := res.Header.Get("Content-Type") == "text/event-stream"; stream != (mode != "") {
			t.Errorf("%s %s: unexpected content type %q", method, path, res.Header.Get("Content-Type"))
		}
		for _, fragment := range fragments {
			if !strings.Contains(string(body), fragment) {
				t.Errorf("%s %s: missing %q", method, path, fragment)
			}
		}
		return string(body)
	}

	request(http.MethodGet, "/add", nil, "", `id="page"`, `id="add-form"`)
	request(http.MethodGet, "/credentials/add", nil, "", `id="page"`, `id="credential-form"`)

	for _, tc := range []struct{ name, query, row string }{
		{"account", "", "account-row-"},
		{"sync", "?from=sync", "sync-row-"},
	} {
		request(http.MethodGet, "/add"+tc.query, nil, "open", `id="detail-dialog"`, `id="add-form"`, "retry: &#39;never&#39;")
		slug := "add_dialog_" + tc.name
		secret := clientSecret(slug)
		form := url.Values{
			"slug": {"empresa_01"}, "name": {"Fictional " + tc.name},
			"client_id": {clientID(slug)}, "client_secret": {secret},
		}
		rejected := request(http.MethodPost, "/accounts"+tc.query, form, "inside",
			"mode replace", `id="add-slug-note"`, `data-field-error data-field-focus`, "An account already uses this ID.")
		if strings.Contains(rejected, "<form") || strings.Contains(rejected, "<input") || strings.Contains(rejected, form.Get("name")) {
			t.Error("the rejected Add account dialog replaced an input or returned a submitted value")
		}
		e.assertNoSecretsIn("rejected Add account dialog", rejected, session, secret)
		form.Set("slug", slug)
		created := request(http.MethodPost, "/accounts"+tc.query, form, "inside",
			`id="detail-body"`, "Authorize in Olist", `id="`+tc.row+slug+`"`)
		e.assertNoSecretsIn("created account detail", created, session, secret)
	}

	request(http.MethodGet, "/credentials/add", nil, "open", `id="detail-dialog"`, `id="credential-form"`)
	rejected := request(http.MethodPost, "/credentials", url.Values{"name": {" "}}, "inside",
		"mode replace", `id="credential-name-note"`, `data-field-error data-field-focus`, admin.MissingCredentialName)
	if strings.Contains(rejected, "<form") || strings.Contains(rejected, "<input") {
		t.Error("the rejected Add credential dialog replaced an input")
	}
	created := request(http.MethodPost, "/credentials", url.Values{"name": {"Fictional dialog client"}}, "inside",
		`id="detail-body"`, `id="new-token"`, "Continue", `id="credential-rows"`)
	token := regexp.MustCompile(`>(olgw_[A-Za-z0-9_-]+)</code>`).FindStringSubmatch(created)
	credential := regexp.MustCompile(`href="(/credentials/[a-f0-9-]+)"[^>]*>Continue`).FindStringSubmatch(created)
	if token == nil || credential == nil {
		t.Fatal("the result lacks the token or the link to the credential")
	}
	e.tokens = append(e.tokens, token[1])
	detail := request(http.MethodGet, credential[1], nil, "inside", `id="detail-body"`, "Add access")
	e.assertNoSecretsIn("credential detail", detail, session)
	g.stop()
	e.assertNoSecretsIn("dashboard logs", e.logs.String(), session, clientSecret("add_dialog_account"), clientSecret("add_dialog_sync"))
}
