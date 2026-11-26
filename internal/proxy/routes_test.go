package proxy

import (
	"regexp"
	"strings"
	"testing"
)

func TestAllowlist(t *testing.T) {
	routes, err := parseRoutes(routeData)
	if err != nil {
		t.Fatalf("parseRoutes: %v", err)
	}
	// The count of JSON GET operations of the reviewed contract
	// (docs/olist-api.md). A new count needs a review.
	if got := len(routes); got != 88 {
		t.Errorf("routes = %d, want 88", got)
	}
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	for line := range strings.Lines(routeData) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "/") {
			path := parameter.ReplaceAllString(line, "123")
			if template, ok := routes.match(path); !ok || parameter.ReplaceAllString(template, "123") != path {
				t.Errorf("path %s of template %s matches %q", path, line, template)
			}
		}
	}
	for _, path := range []string{"/pedidos", "/categorias/todas", "/contatos/tipos", "/contatos/1/pessoas/2"} {
		if _, ok := routes.match(path); !ok {
			t.Errorf("%s is not allowed", path)
		}
	}
	if template, _ := routes.match("/contatos/1/pessoas/2"); template != "/contatos/{idContato}/pessoas/{idPessoa}" {
		t.Errorf("template = %q", template)
	}
	for _, path := range []string{"", "pedidos", "/", "/notas/1/comprovante", "/pedidos/{idPedido}"} {
		if _, ok := routes.match(path); ok {
			t.Errorf("%q is allowed", path)
		}
	}
}

func TestParseRoutesRejects(t *testing.T) {
	for name, data := range map[string]string{
		"empty":           "# comment\n\n",
		"relative":        "pedidos",
		"empty segment":   "/pedidos//x",
		"trailing slash":  "/pedidos/",
		"dot segment":     "/pedidos/..",
		"empty parameter": "/pedidos/{}",
		"part parameter":  "/pedidos/x{id}",
		"query":           "/pedidos?x=1",
	} {
		if _, err := parseRoutes(data); err == nil {
			t.Errorf("%s: parseRoutes accepted %q", name, data)
		}
	}
}
