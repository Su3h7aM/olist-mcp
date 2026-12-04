package gateway_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const modulePrefix = "github.com/Su3h7aM/olist-mcp/"

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %s missing go.mod: %v", root, err)
	}
	return root
}

// TestPackageImportBoundaries enforces the component boundaries of the HTTP
// Gateway and the PostgreSQL replica:
// - No package imports an MCP SDK or an MCP package. MCP is a separate project.
// - internal/query reads the replica. It never reaches storage, Olist, HTTP, or web packages.
// - Pure domain/storage packages stay decoupled from Olist, HTTP, and web.
// - internal/web talks through internal/admin, never directly to Olist or OAuth.
func TestPackageImportBoundaries(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()

	mcpForbidden := []string{
		"github.com/modelcontextprotocol/go-sdk",
		modulePrefix + "internal/mcp",
	}
	queryForbidden := []string{
		"net/http",
		modulePrefix + "internal/storage",
		modulePrefix + "internal/olist",
		modulePrefix + "internal/oauth",
		modulePrefix + "internal/proxy",
		modulePrefix + "internal/web",
	}
	purePackages := map[string]bool{
		"internal/accounts":   true,
		"internal/catalog":    true,
		"internal/jobs":       true,
		"internal/keyring":    true,
		"internal/labels":     true,
		"internal/policy":     true,
		"internal/replica":    true,
		"internal/retry":      true,
		"internal/storage":    true,
		"internal/vocabulary": true,
	}
	pureForbidden := []string{
		"net/http",
		modulePrefix + "internal/olist",
		modulePrefix + "internal/oauth",
		modulePrefix + "internal/proxy",
		modulePrefix + "internal/web",
	}
	webForbidden := []string{
		modulePrefix + "internal/olist",
		modulePrefix + "internal/oauth",
	}

	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			isTest := strings.HasSuffix(path, "_test.go")
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			pkgDir := filepath.ToSlash(filepath.Dir(rel))
			file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parse %s: %v", rel, err)
				return nil
			}
			for _, spec := range file.Imports {
				imp := strings.Trim(spec.Path.Value, `"`)
				if slices.ContainsFunc(mcpForbidden, func(root string) bool { return imp == root || strings.HasPrefix(imp, root+"/") }) {
					t.Errorf("%s imports %q; this repository has no MCP surface", rel, imp)
				}
				// The layer boundaries below apply to production code only.
				if isTest {
					continue
				}
				if pkgDir == "internal/query" && slices.Contains(queryForbidden, imp) {
					t.Errorf("%s imports forbidden package %q (query layer must stay isolated)", rel, imp)
				}
				if purePackages[pkgDir] && slices.Contains(pureForbidden, imp) {
					t.Errorf("%s imports forbidden package %q (domain/storage boundary)", rel, imp)
				}
				if (pkgDir == "internal/web" || strings.HasPrefix(pkgDir, "internal/web/")) && slices.Contains(webForbidden, imp) {
					t.Errorf("%s imports forbidden package %q (dashboard must go through internal/admin)", rel, imp)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestReviewedDirectDependencies enforces that every direct Go module dependency
// in go.mod is explicitly reviewed and recorded.
func TestReviewedDirectDependencies(t *testing.T) {
	reviewed := map[string]string{
		"github.com/a-h/templ":                  "D0045 (dashboard templates)",
		"github.com/google/jsonschema-go":       "pinned OpenAPI contract validation in internal/olistfake",
		"github.com/jackc/pgx/v5":               "D0001 (PostgreSQL driver)",
		"github.com/starfederation/datastar-go": "D0045/D0060 (Datastar SSE)",
		"golang.org/x/crypto":                   "D0042 (Argon2id passwords)",
		"golang.org/x/oauth2":                   "D0011 (Olist OAuth)",
		"golang.org/x/term":                     "D0045 (CLI password prompt)",
		"golang.org/x/time":                     "D0032 (rate limiter)",
	}
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	inRequire := false
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "require (" {
			inRequire = true
			continue
		}
		if inRequire && line == ")" {
			inRequire = false
			continue
		}
		var mod string
		switch {
		case inRequire && line != "" && !strings.HasPrefix(line, "//"):
			if strings.Contains(line, "// indirect") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				mod = fields[0]
			}
		case strings.HasPrefix(line, "require ") && !strings.Contains(line, "// indirect"):
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				mod = fields[1]
			}
		}
		if mod == "" {
			continue
		}
		if _, ok := reviewed[mod]; !ok {
			t.Errorf("go.mod adds unreviewed direct dependency %q: record a decision and add it to TestReviewedDirectDependencies", mod)
		}
	}
}

// TestNoRealOlistHostsInTests ensures test files do not target real Olist endpoints.
func TestNoRealOlistHostsInTests(t *testing.T) {
	allowed := map[string]bool{
		"internal/config/config_test.go":        true, // validates default Olist URLs
		"internal/proxy/request_test.go":        true, // validates host/header stripping
		"internal/tooling/outdated/pin_test.go": true, // validates pinned OpenAPI URL parsing
	}
	root := repoRoot(t)
	for _, top := range []string{"internal", "cmd", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if allowed[rel] || rel == "internal/gateway/arch_test.go" {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(src), "tiny.com.br") {
				t.Errorf("%s references real Olist host tiny.com.br; tests must use fakes", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
