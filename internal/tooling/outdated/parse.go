package main

import (
	"encoding/json"
	"fmt"
)

// goRelease is one entry of the Go download index, https://go.dev/dl/?mode=json.
type goRelease struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
}

// parseGoReleases keeps the stable toolchain releases of the download index.
// The index also lists release candidates, and those are never latest (D0048).
func parseGoReleases(data []byte) ([]version, error) {
	var releases []goRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("go.dev download index: %w", err)
	}
	var versions []version
	for _, release := range releases {
		if !release.Stable {
			continue
		}
		v, err := parseVersion(trimGoPrefix(release.Version))
		if err != nil {
			return nil, fmt.Errorf("go.dev download index: %w", err)
		}
		versions = append(versions, v)
	}
	return versions, nil
}

func trimGoPrefix(release string) string {
	if len(release) > 2 && release[0] == 'g' && release[1] == 'o' {
		return release[2:]
	}
	return release
}

// githubRelease is one entry of a repository's release list.
type githubRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// githubTag is one entry of a repository's tag list, used for a repository that
// publishes tags but no releases.
type githubTag struct {
	Name string `json:"name"`
}

// parseGithubReleases returns the tag of every published release. Drafts and
// releases that the project marks as pre-releases are skipped here; a pre-release
// marker in the tag itself is filtered when the newest version is chosen.
func parseGithubReleases(data []byte) ([]version, error) {
	var releases []githubRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("GitHub release list: %w", err)
	}
	return parseTags(releases, func(release githubRelease) (string, bool) {
		return release.TagName, !release.Draft && !release.Prerelease
	})
}

func parseGithubTags(data []byte) ([]version, error) {
	var tags []githubTag
	if err := json.Unmarshal(data, &tags); err != nil {
		return nil, fmt.Errorf("GitHub tag list: %w", err)
	}
	return parseTags(tags, func(tag githubTag) (string, bool) {
		return tag.Name, true
	})
}

// parseTags turns the tags of a list into versions. A tag that is not a version
// is not an error: a repository may tag its documentation too.
func parseTags[T any](items []T, tagOf func(T) (string, bool)) ([]version, error) {
	var versions []version
	for _, item := range items {
		tag, ok := tagOf(item)
		if !ok {
			continue
		}
		v, err := parseVersion(tag)
		if err != nil {
			continue
		}
		versions = append(versions, v)
	}
	return versions, nil
}

// dockerTagJSON is one tag of a Docker Hub repository as the API reports it: the
// name and the digest of the manifest list.
type dockerTagJSON struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type dockerTagPage struct {
	Next    string          `json:"next"`
	Results []dockerTagJSON `json:"results"`
}

// dockerTag is one tag of an image repository.
type dockerTag struct {
	name    string
	digest  string
	version version
}

// parseDockerTags turns one page of Docker Hub tags into tagged versions. A tag
// that is not a version is dropped here: image repositories also publish aliases
// ("latest", "edge", "alpine") and signature artefacts.
func parseDockerTags(data []byte) (tags []dockerTag, next string, err error) {
	var page dockerTagPage
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, "", fmt.Errorf("Docker Hub tag list: %w", err)
	}
	for _, entry := range page.Results {
		v, err := parseVersion(entry.Name)
		if err != nil {
			continue
		}
		tags = append(tags, dockerTag{name: entry.Name, digest: entry.Digest, version: v})
	}
	return tags, page.Next, nil
}

// parseDockerTagDigest reads the manifest list digest of one tag.
func parseDockerTagDigest(data []byte) (string, error) {
	var tag dockerTagJSON
	if err := json.Unmarshal(data, &tag); err != nil {
		return "", fmt.Errorf("Docker Hub tag: %w", err)
	}
	if tag.Digest == "" {
		return "", fmt.Errorf("Docker Hub tag %s has no digest", tag.Name)
	}
	return tag.Digest, nil
}
