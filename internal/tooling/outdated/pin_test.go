package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestParseMiseConfig(t *testing.T) {
	const config = `# Tool versions and task runner.
[tools]
go = "1.27.4"
"aqua:a-h/templ" = "0.3.1118"
"github:tailwindlabs/tailwindcss" = "4.3.5"

[task_config]
includes = ["scripts"]
`
	pins, err := parseMiseConfig(".mise/config.toml", config)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 3 {
		t.Fatalf("got %d pins, want 3: %+v", len(pins), pins)
	}
	if pins[0].source.kind != sourceGoToolchain || pins[0].raw != "1.27.4" || pins[0].line != 3 {
		t.Errorf("go tool pin = %+v", pins[0])
	}
	if pins[1].source.kind != sourceGitHub || pins[1].source.name != "a-h/templ" || pins[1].name != "mise aqua:a-h/templ" {
		t.Errorf("templ pin = %+v", pins[1])
	}
	if pins[2].source.name != "tailwindlabs/tailwindcss" {
		t.Errorf("tailwind pin = %+v", pins[2])
	}
}

func TestParseMiseConfigRejectsUnknownTool(t *testing.T) {
	if _, err := parseMiseConfig("config.toml", "[tools]\nsome-tool = \"1.0.0\"\n"); err == nil {
		t.Fatal("a tool without a release source must fail")
	}
}

func TestParseGoMod(t *testing.T) {
	const mod = `module example.com/x

go 1.27

require (
	example.com/a v1.0.0
	example.com/b v2.3.4 // indirect
)

require example.com/c v3.0.0

replace example.com/a => ../a
`
	pins, err := parseGoMod("go.mod", mod)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 4 {
		t.Fatalf("got %d pins, want 4: %+v", len(pins), pins)
	}
	if pins[0].source.kind != sourceGoToolchain || pins[0].raw != "1.27" || pins[0].line != 3 {
		t.Errorf("go directive pin = %+v", pins[0])
	}
	want := []string{"example.com/a", "example.com/b", "example.com/c"}
	for i, name := range want {
		pin := pins[i+1]
		if pin.source.kind != sourceModule || pin.source.name != name || pin.name != name {
			t.Errorf("module pin %d = %+v, want %s", i, pin, name)
		}
		if pin.version.suffix != "" {
			t.Errorf("module pin %s kept the comment in the version: %q", name, pin.version.suffix)
		}
	}
}

func TestParseContainerfile(t *testing.T) {
	const containerfile = `FROM docker.io/library/golang:1.27.4-alpine3.24@sha256:70bd AS build
RUN true
FROM docker.io/library/alpine:3.24.4@sha256:f59a
COPY --from=build /out /usr/local/bin
`
	pins, err := parseContainerfile("Containerfile", containerfile)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 2 {
		t.Fatalf("got %d pins, want 2: %+v", len(pins), pins)
	}
	if pins[0].source.name != "library/golang" || pins[0].raw != "1.27.4-alpine3.24" || pins[0].digest != "sha256:70bd" {
		t.Errorf("builder pin = %+v", pins[0])
	}
	if pins[1].name != "alpine image" || pins[1].line != 3 {
		t.Errorf("runtime pin = %+v", pins[1])
	}
}

func TestParseCompose(t *testing.T) {
	const compose = `services:
  gateway:
    image: "${GATEWAY_IMAGE:?Set an image}"
  postgres:
    image: docker.io/library/postgres:18.7-alpine3.24@sha256:0115
`
	pins, err := parseCompose("compose.yaml", compose)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 1 {
		t.Fatalf("got %d pins, want 1 (a variable is not a pin): %+v", len(pins), pins)
	}
	if pins[0].source.name != "library/postgres" || pins[0].line != 5 {
		t.Errorf("postgres pin = %+v", pins[0])
	}
}

func TestParseBundle(t *testing.T) {
	const readme = "`datastar.js` is the unmodified [Datastar v1.0.5 browser bundle](https://github.com/starfederation/datastar/blob/v1.0.5/bundles/datastar.js).\n"
	pins, err := parseBundle("internal/web/assets/README.md", readme)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 1 {
		t.Fatalf("got %d pins, want 1: %+v", len(pins), pins)
	}
	if pins[0].raw != "v1.0.5" || pins[0].source.name != "starfederation/datastar" {
		t.Errorf("bundle pin = %+v", pins[0])
	}
}

func TestParseReferenceTable(t *testing.T) {
	const references = `| directory | project | url | commit | purpose |
| --- | --- | --- | --- | --- |
| Bundle only | Datastar, tag ` + "`v1.0.5`" + ` | https://github.com/starfederation/datastar | ` + "`fb0398`" + ` | Browser bundle. |
| Used icons only | Solar Icons, Linear | https://github.com/saoudi-h/solar-icons | ` + "`93adbd`" + ` | Dashboard icons. |
| ` + "`datastarui/`" + ` | DatastarUI | https://github.com/CoreyCole/datastarui | ` + "`feb9af`" + ` | No releases or tags. |
| ` + "`olist-api-v3/`" + ` | Olist ERP API v3 | https://erp.tiny.com.br/public-api/v3/swagger/swagger.json | sha256 ` + "`5a2bc5`" + ` | Contract. |
| ` + "`impeccable/`" + ` | Impeccable, tag ` + "`skill-v4.11.1`" + ` | https://github.com/pbakaus/impeccable | ` + "`2fc5e1`" + ` | Skills. |
`
	pins, err := parseReferenceTable(".refs/REFERENCES.md", references)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 2 {
		t.Fatalf("got %d pins, want 2 (only rows with a tag on a GitHub project): %+v", len(pins), pins)
	}
	if pins[0].name != "Datastar" || pins[0].raw != "v1.0.5" || pins[0].source.name != "starfederation/datastar" || pins[0].line != 3 {
		t.Errorf("datastar row = %+v", pins[0])
	}
	if pins[1].name != "Impeccable" || pins[1].raw != "skill-v4.11.1" || pins[1].source.name != "pbakaus/impeccable" {
		t.Errorf("impeccable row = %+v", pins[1])
	}
}

func TestParseImageTag(t *testing.T) {
	tests := []struct {
		in         string
		repository string
		tag        string
		digest     string
		err        error
	}{
		{in: "docker.io/library/golang:1.27.4-alpine3.24@sha256:70bd", repository: "library/golang", tag: "1.27.4-alpine3.24", digest: "sha256:70bd"},
		{in: "alpine:3.24.4", repository: "library/alpine", tag: "3.24.4"},
		{in: "chrislusf/seaweedfs:4.55", repository: "chrislusf/seaweedfs", tag: "4.55"},
		{in: "${GATEWAY_IMAGE:?Set an image}", err: errNotAPin},
		{in: "", err: errNotAPin},
		{in: "alpine"},
		{in: "alpine:latest"},
		{in: "ghcr.io/some/project:1.0.0"},
	}
	for _, test := range tests {
		got, err := parseImageTag(test.in)
		if test.err != nil {
			if !errors.Is(err, test.err) {
				t.Errorf("parseImageTag(%q) error = %v, want %v", test.in, err, test.err)
			}
			continue
		}
		if test.tag == "" {
			if err == nil {
				t.Errorf("parseImageTag(%q) = %+v, want an error", test.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseImageTag(%q): %v", test.in, err)
			continue
		}
		if got.repository != test.repository || got.tag != test.tag || got.digest != test.digest {
			t.Errorf("parseImageTag(%q) = %+v, want {%s %s %s}", test.in, got, test.repository, test.tag, test.digest)
		}
	}
}

func TestUnpinnedImagesFail(t *testing.T) {
	if _, err := parseContainerfile("Containerfile", "FROM alpine\n"); err == nil {
		t.Error("a base image without a version tag must fail")
	}
	if _, err := parseCompose("compose.yaml", "services:\n  db:\n    image: postgres:latest\n"); err == nil {
		t.Error("a Compose image without a version tag must fail")
	}
	if _, err := parseBundle("README.md", "no version here\n"); err == nil {
		t.Error("a bundle README without a version must fail")
	}
	if _, err := parseReferenceTable(".refs/REFERENCES.md", "| dir | project | url | commit | purpose |\n| - | - | - | - | - |\n| x | Tool, tag `v1.0.0` | https://gitlab.com/x/y | `abc` | z |\n"); err == nil {
		t.Error("a tag on a project that is not on GitHub must fail, not vanish")
	}
}

// TestCollectPins reads the pins of this repository: a file the check cannot
// read, or a pin it cannot parse, must fail here and not in a silent report.
func TestCollectPins(t *testing.T) {
	root := "../../.."
	pins, err := collectPins(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) < 20 {
		t.Fatalf("got %d pins; the check should cover every pin of the repository", len(pins))
	}
	for _, pin := range pins {
		if pin.file == "" || pin.line < 1 || pin.name == "" || pin.raw == "" {
			t.Errorf("incomplete pin %+v", pin)
		}
		if _, err := os.Stat(filepath.Join(root, pin.file)); err != nil {
			t.Errorf("pin %+v: %v", pin, err)
		}
	}
}

func TestCollectPinsFailsOnMissingFile(t *testing.T) {
	if _, err := collectPins(t.TempDir()); err == nil {
		t.Fatal("a missing pin file must be an error")
	}
}
