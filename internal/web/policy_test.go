package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/web/components/solar"
)

const datastarBundleSHA256 = "7380e0344b7f937d80ad70ededa1c28578173157ee4748be1850991491d911fd"

// TestDashboardSourcePolicy enforces the static dashboard rules from D0045 and D0060:
// - Datastar is the only JavaScript asset (no custom JS files, no inline scripts).
// - No custom font files.
// - No inline style attributes, no inline HTML on* handlers, and no templ.Raw.
// - Theme colors live only in styles/theme.css (and assets/favicon.svg).
func TestDashboardSourcePolicy(t *testing.T) {
	inlineEvent := regexp.MustCompile(`\bon[a-z]+\s*=`)
	literalColor := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(?:rgb|rgba|hsl|hsla)\(`)
	scriptTag := regexp.MustCompile(`<script\b[^>]*>`)
	fset := token.NewFileSet()

	err := fs.WalkDir(os.DirFS("."), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if strings.HasSuffix(path, ".js") && path != "assets/datastar.js" {
			t.Errorf("%s: custom JavaScript files are forbidden (D0060)", path)
		}
		for _, ext := range []string{".woff", ".woff2", ".ttf", ".otf"} {
			if strings.HasSuffix(path, ext) {
				t.Errorf("%s: custom font files are forbidden", path)
			}
		}
		if strings.HasSuffix(path, "_templ.go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(source)

		if strings.HasPrefix(path, "styles/") && strings.HasSuffix(path, ".css") && path != "styles/theme.css" {
			if match := literalColor.FindString(text); match != "" {
				t.Errorf("%s: literal color %q outside styles/theme.css", path, match)
			}
			return nil
		}
		if !strings.HasSuffix(path, ".templ") && !strings.HasSuffix(path, ".go") {
			return nil
		}

		if strings.Contains(text, `style="`) || strings.Contains(text, "style={") {
			t.Errorf("%s: inline style attribute violates strict CSP", path)
		}
		for _, loc := range inlineEvent.FindAllStringIndex(text, -1) {
			prefix := text[:loc[0]]
			if strings.HasSuffix(prefix, "data-") || strings.HasSuffix(prefix, "-") {
				continue
			}
			t.Errorf("%s: inline event handler %q violates CSP", path, text[loc[0]:loc[1]])
		}
		for _, tag := range scriptTag.FindAllString(text, -1) {
			if path != "layout.templ" || !strings.Contains(tag, "src=") {
				t.Errorf("%s: inline or misplaced script tag %q (D0060)", path, tag)
			}
		}
		if strings.HasSuffix(path, ".templ") {
			if strings.Contains(text, "templ.Raw(") {
				t.Errorf("%s: templ.Raw is forbidden", path)
			}
			if match := literalColor.FindString(text); match != "" {
				t.Errorf("%s: literal color %q; use theme tokens", path, match)
			}
			return nil
		}

		// Go files: check AST for templ.Raw calls.
		file, err := parser.ParseFile(fset, path, source, 0)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Raw" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "templ" {
				t.Errorf("%s: templ.Raw is forbidden", path)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestVendoredDatastarBundle verifies the embedded Datastar bundle digest and license notice.
func TestVendoredDatastarBundle(t *testing.T) {
	bundle, err := assetFiles.ReadFile("assets/datastar.js")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundle)
	if got := hex.EncodeToString(sum[:]); got != datastarBundleSHA256 {
		t.Fatalf("assets/datastar.js SHA-256 = %s, want %s", got, datastarBundleSHA256)
	}
	license, err := assetFiles.ReadFile("assets/datastar.LICENSE.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(license), "MIT") {
		t.Fatal("assets/datastar.LICENSE.txt missing MIT license notice")
	}
}

// TestSolarAssetProvenance verifies favicon.svg matches solar.Server path geometry
// and decorative Solar icons set aria-hidden and currentColor.
func TestSolarAssetProvenance(t *testing.T) {
	favicon, err := assetFiles.ReadFile("assets/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	var iconBuf strings.Builder
	if err := solar.Server("").Render(t.Context(), &iconBuf); err != nil {
		t.Fatal(err)
	}
	rendered := iconBuf.String()
	mustContain(t, "solar.Server", rendered, `aria-hidden="true"`, `stroke="currentColor"`)

	faviconPaths := svgPathData(t, string(favicon))
	serverPaths := svgPathData(t, rendered)
	if len(faviconPaths) == 0 || !slices.Equal(faviconPaths, serverPaths) {
		t.Fatalf("favicon.svg paths %v != solar.Server paths %v", faviconPaths, serverPaths)
	}
}

func svgPathData(t *testing.T, markup string) []string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(markup))
	var paths []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return paths
		}
		if err != nil {
			t.Fatalf("decode svg: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "path" {
			continue
		}
		for _, attr := range start.Attr {
			if attr.Name.Local == "d" {
				paths = append(paths, attr.Value)
			}
		}
	}
}

// TestSignedInPagesHaveFocusableHeading verifies every main signed-in page has an
// h1 target with tabindex="-1" and outline-none for in-place navigation focus.
func TestSignedInPagesHaveFocusableHeading(t *testing.T) {
	heading := regexp.MustCompile(`<h1\b[^>]*>`)
	f := newCredentialsFixture(t)
	a := newActivityFixture(t)

	pages := map[string]string{
		"/":                f.get("/", http.StatusOK),
		"/credentials":     f.get("/credentials", http.StatusOK),
		"/credentials/add": f.get("/credentials/add", http.StatusOK),
		"/add":             f.get("/add", http.StatusOK),
		"/log":             a.get("/log", http.StatusOK),
		"/usage":           a.get("/usage", http.StatusOK),
		"/audit":           a.get("/audit", http.StatusOK),
	}
	for path, body := range pages {
		tags := heading.FindAllString(body, -1)
		if len(tags) != 1 {
			t.Errorf("%s: found %d <h1> tags, want 1", path, len(tags))
			continue
		}
		if !strings.Contains(tags[0], `tabindex="-1"`) || !strings.Contains(tags[0], "outline-none") {
			t.Errorf("%s: <h1> %q must include tabindex=\"-1\" and outline-none", path, tags[0])
		}
	}
}

// TestDashboardFilterAccessibility enforces progressive-enhancement and search
// input hygiene on rendered dashboard filter surfaces:
// - Every filter <form method="get"> has a <noscript> submit fallback.
// - Every <input type="search"> sets autocomplete="off".
func TestDashboardFilterAccessibility(t *testing.T) {
	f := newCredentialsFixture(t)
	a := newActivityFixture(t)
	searchInput := regexp.MustCompile(`<input\b[^>]*type="search"[^>]*>`)
	getForm := regexp.MustCompile(`<form\b[^>]*method="get"[^>]*>[\s\S]*?</form>`)

	pages := map[string]string{
		"/":            f.get("/", http.StatusOK),
		"/credentials": f.get("/credentials", http.StatusOK),
		"/log":         a.get("/log", http.StatusOK),
		"/audit":       a.get("/audit", http.StatusOK),
	}
	for path, body := range pages {
		for _, tag := range searchInput.FindAllString(body, -1) {
			if !strings.Contains(tag, `autocomplete="off"`) {
				t.Errorf("%s: search input %q missing autocomplete=\"off\"", path, tag)
			}
		}
		for _, form := range getForm.FindAllString(body, -1) {
			if !strings.Contains(form, "<noscript>") {
				t.Errorf("%s: GET filter form missing <noscript> submit fallback", path)
			}
		}
	}
}
