package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAgainst(t *testing.T) {
	p := pin{version: mustParse(t, "1.2.3"), raw: "1.2.3"}
	if got := p.against(parseAll(t, "1.2.3")); got.behind || got.skip != "" {
		t.Errorf("current pin reported %+v", got)
	}
	if got := p.against(parseAll(t, "1.2.4")); !got.behind || got.latest != "1.2.4" {
		t.Errorf("newer release reported %+v", got)
	}
	if got := p.against(parseAll(t, "1.2.4-rc1")); got.skip == "" {
		t.Errorf("a pre-release only must skip, got %+v", got)
	}
}

func TestAgainstVersion(t *testing.T) {
	// A module can move from a pseudo-version to a tagged release, which has no
	// release shape of its own.
	p := pin{version: mustParse(t, "v0.0.0-20240606120523-5a60cdf6a761"), raw: "v0.0.0-20240606120523-5a60cdf6a761"}
	if got := p.againstVersion(mustParse(t, "v0.1.0")); !got.behind || got.latest != "v0.1.0" {
		t.Errorf("pseudo-version pin reported %+v", got)
	}

	// The go directive holds major.minor only.
	p = pin{version: mustParse(t, "1.27"), raw: "1.27"}
	if got := p.againstVersion(mustParse(t, "1.27.4")); got.behind {
		t.Errorf("go directive reported %+v for a patch release", got)
	}
	if got := p.againstVersion(mustParse(t, "1.28.0")); !got.behind {
		t.Errorf("go directive did not report a new minor release: %+v", got)
	}
}

func TestReport(t *testing.T) {
	findings := []finding{{name: "postgres image", file: "compose.yaml", line: 5, current: "18.7", latest: "19.0"}}
	skips := []skipped{{name: "mcp-dir/olist-mcp", file: ".refs/REFERENCES.md", line: 9, version: "v0.1.0", reason: "no release or tag"}}

	stdout, stderr, code := reportTo(t, 3, findings, skips, nil)
	if code != exitBehind {
		t.Errorf("exit code = %d, want %d", code, exitBehind)
	}
	for _, want := range []string{"behind", "18.7 -> 19.0", "skip", "no release or tag", "1 of 2 pins behind"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not hold %q:\n%s", want, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
}

func TestReportCurrent(t *testing.T) {
	stdout, _, code := reportTo(t, 3, nil, nil, nil)
	if code != exitCurrent {
		t.Errorf("exit code = %d, want %d", code, exitCurrent)
	}
	if !strings.Contains(stdout, "all 3 pins are current") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestReportIncomplete(t *testing.T) {
	stdout, stderr, code := reportTo(t, 3, nil, nil, []error{errString("GET https://go.dev: no such host")})
	if code != exitIncomplete {
		t.Errorf("exit code = %d, want %d", code, exitIncomplete)
	}
	if strings.Contains(stdout, "current") {
		t.Errorf("a failed request must never report all current:\n%s", stdout)
	}
	if !strings.Contains(stderr, "incomplete") || !strings.Contains(stderr, "no such host") {
		t.Errorf("stderr = %q", stderr)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func reportTo(t *testing.T, total int, findings []finding, skips []skipped, errs []error) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := report(&stdout, &stderr, total, findings, skips, errs)
	return stdout.String(), stderr.String(), code
}
