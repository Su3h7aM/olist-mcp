package main

import "testing"

func TestParseGoReleases(t *testing.T) {
	const index = `[
 {"version": "go1.27.4", "stable": true},
 {"version": "go1.28rc1", "stable": false},
 {"version": "go1.27.3", "stable": true}
]`
	versions, err := parseGoReleases([]byte(index))
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 {
		t.Fatalf("got %d stable releases, want 2: %v", len(versions), versions)
	}
	pin := mustParse(t, "1.27")
	got, ok := newest(versions, pin)
	if !ok || got.String() != "1.27.4" {
		t.Fatalf("newest = %v, %t; want 1.27.4", got, ok)
	}
}

func TestParseGithubReleases(t *testing.T) {
	const releases = `[
 {"tag_name": "v4.12.0", "draft": false, "prerelease": false},
 {"tag_name": "v4.13.0", "draft": true, "prerelease": false},
 {"tag_name": "v4.13.0-rc1", "draft": false, "prerelease": true},
 {"tag_name": "docs-2026", "draft": false, "prerelease": false}
]`
	versions, err := parseGithubReleases([]byte(releases))
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 {
		t.Fatalf("got %v; want only the published stable release", versions)
	}
	if versions[0].String() != "v4.12.0" {
		t.Fatalf("got %q, want v4.12.0", versions[0])
	}
}

func TestParseGithubTags(t *testing.T) {
	const tags = `[{"name": "v0.1.0"}, {"name": "nightly"}]`
	versions, err := parseGithubTags([]byte(tags))
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].String() != "v0.1.0" {
		t.Fatalf("got %v, want only v0.1.0", versions)
	}
}

func TestParseDockerTags(t *testing.T) {
	const page = `{
 "next": "https://hub.docker.com/v2/repositories/library/postgres/tags?page=2",
 "results": [
  {"name": "19.0-alpine3.24", "digest": "sha256:aaaa"},
  {"name": "19rc2-alpine3.24", "digest": "sha256:bbbb"},
  {"name": "19-alpine3.24", "digest": "sha256:cccc"},
  {"name": "alpine", "digest": "sha256:dddd"},
  {"name": "sha256-8e276ca.sig", "digest": "sha256:eeee"}
 ]
}`
	tags, next, err := parseDockerTags([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	if next == "" {
		t.Error("the next page link was lost")
	}
	if len(tags) != 3 {
		t.Fatalf("got %d versions, want 3 (aliases and signature tags are not versions): %v", len(tags), tags)
	}
	pin := mustParse(t, "18.7-alpine3.24")
	var candidates []version
	for _, tag := range tags {
		candidates = append(candidates, tag.version)
	}
	got, ok := newest(candidates, pin)
	if !ok || got.String() != "19.0-alpine3.24" {
		t.Fatalf("newest = %v, %t; want 19.0-alpine3.24", got, ok)
	}
}

func TestParseDockerTagDigest(t *testing.T) {
	const tag = `{"name": "3.24.4", "digest": "sha256:f59a"}`
	digest, err := parseDockerTagDigest([]byte(tag))
	if err != nil {
		t.Fatal(err)
	}
	if digest != "sha256:f59a" {
		t.Fatalf("digest = %q", digest)
	}
	if _, err := parseDockerTagDigest([]byte(`{"name": "x"}`)); err == nil {
		t.Fatal("a tag without a digest must fail")
	}
}
