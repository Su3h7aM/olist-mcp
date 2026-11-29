package main

import "testing"

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		prefix string
		suffix string
	}{
		{in: "1.27.4", want: "1.27.4"},
		{in: "v1.0.5", want: "v1.0.5", prefix: "v"},
		{in: "skill-v4.11.1", want: "skill-v4.11.1", prefix: "skill-v"},
		{in: "18.7-alpine3.24", want: "18.7-alpine3.24", suffix: "-alpine3.24"},
		{in: "1.27.4-alpine3.24", want: "1.27.4-alpine3.24", suffix: "-alpine3.24"},
		{in: "v0.0.0-20240606120523-5a60cdf6a761", want: "v0.0.0-20240606120523-5a60cdf6a761", prefix: "v", suffix: "-20240606120523-5a60cdf6a761"},
		{in: "19rc2", want: "19rc2", suffix: "rc2"},
		{in: "20260805", want: "20260805"},
	}
	for _, test := range tests {
		got, err := parseVersion(test.in)
		if err != nil {
			t.Errorf("parseVersion(%q): %v", test.in, err)
			continue
		}
		if got.String() != test.want {
			t.Errorf("parseVersion(%q).String() = %q, want %q", test.in, got.String(), test.want)
		}
		if got.prefix != test.prefix || got.suffix != test.suffix {
			t.Errorf("parseVersion(%q) = {%q %v %q}, want prefix %q suffix %q", test.in, got.prefix, got.parts, got.suffix, test.prefix, test.suffix)
		}
	}
}

func TestParseVersionRejects(t *testing.T) {
	for _, in := range []string{"", "latest", "edge", "sha256-8e276ca", "release-1.2.3", "1..2", "1."} {
		if got, err := parseVersion(in); err == nil {
			t.Errorf("parseVersion(%q) = %v, want an error", in, got)
		}
	}
}

func TestCompare(t *testing.T) {
	a, err := parseVersion("1.9.0")
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseVersion("1.10.0")
	if err != nil {
		t.Fatal(err)
	}
	if compare(a, b, 3) != -1 || compare(b, a, 3) != 1 || compare(a, a, 3) != 0 {
		t.Fatalf("compare does not order 1.9.0 and 1.10.0")
	}
	// A pin of major.minor compares at its own precision.
	if compare(b, a, 1) != 0 {
		t.Fatalf("compare at one group reported a difference")
	}
}

func TestCompatible(t *testing.T) {
	tests := []struct {
		pin, candidate string
		want           bool
	}{
		{pin: "0.3.1118", candidate: "v0.3.1118", want: true},
		{pin: "v1.0.5", candidate: "v1.0.6", want: true},
		{pin: "1.27", candidate: "1.27.4", want: true},
		{pin: "3.24.4", candidate: "20260805", want: false},
		{pin: "18.7-alpine3.24", candidate: "19-alpine3.24", want: false},
		{pin: "18.7-alpine3.24", candidate: "19.0-alpine3.24", want: true},
		{pin: "18.7-alpine3.24", candidate: "19.0-trixie", want: false},
		{pin: "skill-v4.11.1", candidate: "cli-v4.12.0", want: false},
		{pin: "skill-v4.11.1", candidate: "skill-v4.12.0", want: true},
	}
	for _, test := range tests {
		pin, err := parseVersion(test.pin)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", test.pin, err)
		}
		candidate, err := parseVersion(test.candidate)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", test.candidate, err)
		}
		if got := pin.compatible(candidate); got != test.want {
			t.Errorf("%q compatible with %q = %t, want %t", test.pin, test.candidate, got, test.want)
		}
	}
}

func TestStable(t *testing.T) {
	for _, in := range []string{"1.0.5", "18.7-alpine3.24", "3.24.4", "skill-v4.12.0"} {
		v, err := parseVersion(in)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", in, err)
		}
		if !v.stable() {
			t.Errorf("%q is stable, but the filter dropped it", in)
		}
	}
	for _, in := range []string{"19rc2", "19.0-rc1", "2.0-beta.1", "1.0.0-alpha1", "1.0.0-dev", "19.0-alpine3.24-rc2"} {
		v, err := parseVersion(in)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", in, err)
		}
		if v.stable() {
			t.Errorf("%q is a pre-release, but the filter kept it", in)
		}
	}
}

func TestNewestSkipsPrereleases(t *testing.T) {
	pin := mustParse(t, "18.7-alpine3.24")
	candidates := parseAll(t, "18.7-alpine3.24", "18.8-alpine3.24", "19.0-alpine3.24-rc2", "19rc2-alpine3.24", "19-alpha3.24", "19.0-alpine3.23")

	got, ok := newest(candidates, pin)
	if !ok {
		t.Fatal("newest found no release")
	}
	if got.String() != "18.8-alpine3.24" {
		t.Fatalf("newest = %q, want the newest stable release 18.8-alpine3.24", got)
	}
}

func TestNewestKeepsThePatchOfALanguagePin(t *testing.T) {
	pin := mustParse(t, "1.27")
	got, ok := newest(parseAll(t, "1.26.9", "1.27.4"), pin)
	if !ok {
		t.Fatal("newest found no release")
	}
	if compare(got, pin, len(pin.parts)) != 0 {
		t.Fatalf("newest = %q, want a release of 1.27", got)
	}
}

func TestNewestWithNoMatch(t *testing.T) {
	pin := mustParse(t, "v1.0.5")
	if got, ok := newest(parseAll(t, "v2.0.0-rc1"), pin); ok {
		t.Fatalf("newest = %q, want no match", got)
	}
}

func mustParse(t *testing.T, in string) version {
	t.Helper()
	v, err := parseVersion(in)
	if err != nil {
		t.Fatalf("parseVersion(%q): %v", in, err)
	}
	return v
}

func parseAll(t *testing.T, inputs ...string) []version {
	t.Helper()
	versions := make([]version, 0, len(inputs))
	for _, in := range inputs {
		versions = append(versions, mustParse(t, in))
	}
	return versions
}
