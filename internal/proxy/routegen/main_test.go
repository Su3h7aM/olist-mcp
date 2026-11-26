package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = `{"paths":{
 "/things/{idThing}":{"get":{"parameters":[{"name":"idThing","in":"path","schema":{"type":"integer"}}],
  "responses":{"200":{"content":{"application/json":{}}}}}},
 "/things":{"get":{"responses":{"200":{"content":{"application/json":{}}}}},"post":{}},
 "/things/file":{"get":{"responses":{"200":{"content":{"text/html":{},"application/pdf":{}}}}}},
 "/things/empty":{"get":{"responses":{"204":{}}}},
 "/writes":{"post":{}}
}}`

func TestGenerate(t *testing.T) {
	got, err := generate([]byte(fixture))
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	_, body, _ := strings.Cut(string(got), "# Source SHA-256: ")
	_, body, _ = strings.Cut(body, "\n")
	want := "# excluded: /things/empty (response: )\n" +
		"# excluded: /things/file (response: application/pdf, text/html)\n" +
		"/things\n/things/{idThing}\n"
	if body != want {
		t.Errorf("list =\n%s\nwant\n%s", body, want)
	}
}

func TestGenerateRejects(t *testing.T) {
	for name, spec := range map[string]string{
		"not JSON":       `openapi: 3.0.0`,
		"no operation":   `{"paths":{}}`,
		"text parameter": strings.Replace(fixture, `"integer"`, `"string"`, 1),
	} {
		if _, err := generate([]byte(spec)); err == nil {
			t.Errorf("%s: generate accepted the document", name)
		}
	}
}

func TestRunRejectsUnreviewedSpec(t *testing.T) {
	dir := t.TempDir()
	spec, out := filepath.Join(dir, "spec.json"), filepath.Join(dir, "routes.txt")
	if err := os.WriteFile(spec, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(spec, out); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("run = %v, want a hash error", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("run wrote the allowlist")
	}
}
