package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// The public endpoints the check reads. None of them needs a credential and none
// of them receives project data.
const (
	goReleaseIndex = "https://go.dev/dl/?mode=json"
	githubReleases = "https://api.github.com/repos/%s/releases?per_page=100"
	githubTags     = "https://api.github.com/repos/%s/tags?per_page=100"
	dockerHubTags  = "https://hub.docker.com/v2/repositories/%s/tags?page_size=100"
	dockerHubTag   = "https://hub.docker.com/v2/repositories/%s/tags/%s"
)

// dockerTagPages bounds the tag pages that one image repository is read from.
// The API orders tags by last update, so the newest release is on the first page.
const dockerTagPages = 3

// fetcher reads the release endpoints and keeps every answer of one run, so a
// project pinned twice costs one request.
type fetcher struct {
	client *http.Client

	goReleases    []version
	goReleasesSet bool
	goReleasesErr error

	github map[string]answer[[]version]
	docker map[string]answer[[]dockerTag]
}

type answer[T any] struct {
	value T
	err   error
}

func newFetcher() *fetcher {
	return &fetcher{
		client: &http.Client{Timeout: 30 * time.Second},
		github: map[string]answer[[]version]{},
		docker: map[string]answer[[]dockerTag]{},
	}
}

// goToolchain returns every stable toolchain release.
func (f *fetcher) goToolchain(ctx context.Context) ([]version, error) {
	if !f.goReleasesSet {
		f.goReleases, f.goReleasesErr = f.versions(ctx, goReleaseIndex, parseGoReleases)
		f.goReleasesSet = true
	}
	return f.goReleases, f.goReleasesErr
}

// githubVersions returns the tags of the releases of one repository, and its
// tags when it publishes no release.
func (f *fetcher) githubVersions(ctx context.Context, repository string) ([]version, error) {
	if cached, ok := f.github[repository]; ok {
		return cached.value, cached.err
	}
	versions, err := f.versions(ctx, fmt.Sprintf(githubReleases, repository), parseGithubReleases)
	if err == nil && len(versions) == 0 {
		versions, err = f.versions(ctx, fmt.Sprintf(githubTags, repository), parseGithubTags)
	}
	if err != nil {
		err = fmt.Errorf("GitHub %s: %w", repository, err)
	}
	f.github[repository] = answer[[]version]{value: versions, err: err}
	return versions, err
}

// dockerTags returns the tags of one image repository.
func (f *fetcher) dockerTags(ctx context.Context, repository string) ([]dockerTag, error) {
	if cached, ok := f.docker[repository]; ok {
		return cached.value, cached.err
	}
	var tags []dockerTag
	page := fmt.Sprintf(dockerHubTags, repository)
	for i := 0; i < dockerTagPages && page != ""; i++ {
		data, err := f.get(ctx, page)
		if err != nil {
			err = fmt.Errorf("Docker Hub %s: %w", repository, err)
			f.docker[repository] = answer[[]dockerTag]{err: err}
			return nil, err
		}
		entries, next, err := parseDockerTags(data)
		if err != nil {
			err = fmt.Errorf("Docker Hub %s: %w", repository, err)
			f.docker[repository] = answer[[]dockerTag]{err: err}
			return nil, err
		}
		tags = append(tags, entries...)
		page = next
	}
	f.docker[repository] = answer[[]dockerTag]{value: tags}
	return tags, nil
}

// dockerDigest returns the manifest list digest that the registry serves today
// for one tag, which tells whether a pinned digest still matches.
func (f *fetcher) dockerDigest(ctx context.Context, repository, tag string) (string, error) {
	data, err := f.get(ctx, fmt.Sprintf(dockerHubTag, repository, url.PathEscape(tag)))
	if err != nil {
		return "", fmt.Errorf("Docker Hub %s:%s: %w", repository, tag, err)
	}
	digest, err := parseDockerTagDigest(data)
	if err != nil {
		return "", fmt.Errorf("Docker Hub %s:%s: %w", repository, tag, err)
	}
	return digest, nil
}

// versions reads one endpoint and turns it into versions.
func (f *fetcher) versions(ctx context.Context, endpoint string, parse func([]byte) ([]version, error)) ([]version, error) {
	data, err := f.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	return parse(data)
}

// get reads one endpoint. A failed request is always an error: the check must
// never report "all current" for a file it could not read.
func (f *fetcher) get(ctx context.Context, endpoint string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "olist-mcp-outdated")
	if strings.Contains(endpoint, "api.github.com") {
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}

	response, err := f.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", endpoint, err)
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusTooManyRequests, response.StatusCode == http.StatusForbidden && response.Header.Get("X-RateLimit-Remaining") == "0":
		return nil, fmt.Errorf("GET %s: request limit reached, try again in a few minutes", endpoint)
	case response.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GET %s: %s", endpoint, response.Status)
	}
	return io.ReadAll(io.LimitReader(response.Body, 16<<20))
}

// moduleLatest returns the newest version the Go module proxy reports for every
// module of paths, read from one `go list -m -u` command. A module without an
// update maps to its pinned version, and a module the command does not report is
// a gap in the check.
func moduleLatest(ctx context.Context, root string, paths []string) (map[string]version, error) {
	if len(paths) == 0 {
		return map[string]version{}, nil
	}
	args := append([]string{"list", "-m", "-u", "-f", "{{.Path}}\t{{.Version}}\t{{with .Update}}{{.Version}}{{end}}"}, paths...)
	command := exec.CommandContext(ctx, "go", args...)
	command.Dir = root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -m -u: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	latest := make(map[string]version, len(paths))
	for _, line := range strings.Split(string(output), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		// The third field is empty when the module is current, so a module line
		// may end in a tab; splitting all fields and not trimming the output as a
		// whole keeps the last line complete.
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			return nil, fmt.Errorf("go list -m -u: cannot read %q", line)
		}
		newest := strings.TrimSpace(fields[1])
		if len(fields) > 2 && strings.TrimSpace(fields[2]) != "" {
			newest = strings.TrimSpace(fields[2])
		}
		v, err := parseVersion(newest)
		if err != nil {
			return nil, fmt.Errorf("go list -m -u: module %s: %w", fields[0], err)
		}
		latest[fields[0]] = v
	}
	return latest, nil
}
