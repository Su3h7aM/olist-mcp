package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// errNotAPin marks a value that holds no pin: a setting from a variable, or an
// image that a file does not pin at all. Every other parse failure is an error,
// so a pin is never silently left out of the report.
var errNotAPin = errors.New("not a pin")

// sourceKind says where the latest stable release of the thing a pin holds comes
// from. Each source is a public, unauthenticated endpoint.
type sourceKind int

const (
	sourceGoToolchain sourceKind = iota // https://go.dev/dl/
	sourceGitHub                        // https://api.github.com
	sourceDockerHub                     // https://hub.docker.com/v2/repositories
	sourceModule                        // the Go module proxy, through `go list -m -u`
)

// source names the project whose latest release a pin must match.
type source struct {
	kind sourceKind
	name string // GitHub owner/repository, Docker Hub repository or module path
}

// pin is one version found in one file.
type pin struct {
	file    string // path relative to the repository root
	line    int    // 1-based line of the pin in that file
	name    string // what the pin names, for the report
	source  source
	raw     string // the version or tag as written in the file
	version version
	digest  string // image digest as written in the file, empty when there is none
}

// imageTag is the parsed form of a container image reference.
type imageTag struct {
	repository string // Docker Hub repository, for example "library/postgres"
	tag        string
	digest     string
}

// pinSource is one file that holds pins. A path may be a glob, so that a new
// Compose file is checked without a change here.
type pinSource struct {
	path  string
	parse func(string, string) ([]pin, error)
}

// pinSources lists the files that hold pins, in report order.
var pinSources = []pinSource{
	{".mise/config.toml", parseMiseConfig},
	{"go.mod", parseGoMod},
	{"Containerfile", parseContainerfile},
	{"compose*.yaml", parseCompose},
	{"internal/web/assets/README.md", parseBundle},
	{".refs/REFERENCES.md", parseReferenceTable},
}

// collectPins reads every pin of the repository rooted at root. It fails on a
// missing file: a silently skipped file would report "all current".
func collectPins(root string) ([]pin, error) {
	var pins []pin
	for _, source := range pinSources {
		paths, err := filepath.Glob(filepath.Join(root, source.path))
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("no file matches %s", source.path)
		}
		for _, path := range paths {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil, err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			found, err := source.parse(rel, string(data))
			if err != nil {
				return nil, err
			}
			pins = append(pins, found...)
		}
	}
	return pins, nil
}

// newPin builds a pin and parses its version, so a pin the check cannot read
// fails loudly instead of disappearing from the report.
func newPin(file string, line int, name string, src source, raw, digest string) (pin, error) {
	v, err := parseVersion(raw)
	if err != nil {
		return pin{}, fmt.Errorf("%s:%d: %s: %w", file, line, name, err)
	}
	return pin{file: file, line: line, name: name, source: src, raw: raw, version: v, digest: digest}, nil
}

// parseMiseConfig reads the pin of every tool in the [tools] section.
func parseMiseConfig(file, data string) ([]pin, error) {
	var pins []pin
	section := ""
	for i, line := range strings.Split(data, "\n") {
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "[") {
			section = strings.Trim(text, "[]")
			continue
		}
		if section != "tools" || text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			continue
		}
		key = strings.Trim(strings.TrimSpace(key), `"`)
		value = strings.Trim(strings.TrimSpace(value), `"`)

		var src source
		switch {
		case key == "go":
			src = source{kind: sourceGoToolchain, name: "go"}
		case strings.HasPrefix(key, "aqua:"):
			src = source{kind: sourceGitHub, name: strings.TrimPrefix(key, "aqua:")}
		case strings.HasPrefix(key, "github:"):
			src = source{kind: sourceGitHub, name: strings.TrimPrefix(key, "github:")}
		default:
			return nil, fmt.Errorf("%s:%d: tool %q has no release source", file, i+1, key)
		}
		p, err := newPin(file, i+1, "mise "+key, src, value, "")
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, nil
}

var (
	goDirective = regexp.MustCompile(`^go\s+(\S+)$`)
	moduleLine  = regexp.MustCompile(`^([\w./-]+)\s+(v\S+)\s*(//.*)?$`)
)

// parseGoMod reads the go directive and every module of the require blocks.
func parseGoMod(file, data string) ([]pin, error) {
	var pins []pin
	inRequire := false
	for i, line := range strings.Split(data, "\n") {
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "//") {
			continue
		}
		switch {
		case text == "require (":
			inRequire = true
			continue
		case inRequire && text == ")":
			inRequire = false
			continue
		}

		if match := goDirective.FindStringSubmatch(text); match != nil {
			// The go directive holds a language version (major.minor), so its
			// pin must not follow patch releases of the toolchain.
			p, err := newPin(file, i+1, "go directive", source{kind: sourceGoToolchain, name: "go"}, match[1], "")
			if err != nil {
				return nil, err
			}
			pins = append(pins, p)
			continue
		}
		if !inRequire && !strings.HasPrefix(text, "require ") {
			continue
		}

		text = strings.TrimPrefix(text, "require ")
		match := moduleLine.FindStringSubmatch(text)
		if match == nil {
			return nil, fmt.Errorf("%s:%d: cannot read module line %q", file, i+1, text)
		}
		path, versionText := match[1], match[2]
		p, err := newPin(file, i+1, path, source{kind: sourceModule, name: path}, versionText, "")
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, nil
}

// parseContainerfile reads the image of every FROM instruction.
func parseContainerfile(file, data string) ([]pin, error) {
	var pins []pin
	for i, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.ToUpper(fields[0]) != "FROM" {
			continue
		}
		p, err := imagePin(file, i+1, fields[1])
		if errors.Is(err, errNotAPin) {
			continue
		}
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, nil
}

// parseCompose reads the image of every service. A value built from a variable
// is a setting, not a pin.
func parseCompose(file, data string) ([]pin, error) {
	var pins []pin
	for i, line := range strings.Split(data, "\n") {
		text := strings.TrimSpace(line)
		value, ok := strings.CutPrefix(text, "image:")
		if !ok {
			continue
		}
		p, err := imagePin(file, i+1, strings.Trim(strings.TrimSpace(value), `"'`))
		if errors.Is(err, errNotAPin) {
			continue
		}
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, nil
}

// imagePin reads one image reference. A literal image that pins no version is an
// error: D0048 keeps every pin exact.
func imagePin(file string, line int, value string) (pin, error) {
	ref, err := parseImageTag(value)
	if err != nil {
		return pin{}, fmt.Errorf("%s:%d: %w", file, line, err)
	}
	name := strings.TrimPrefix(ref.repository, "library/") + " image"
	return newPin(file, line, name, source{kind: sourceDockerHub, name: ref.repository}, ref.tag, ref.digest)
}

// parseImageTag parses "docker.io/library/postgres:18.7-alpine3.24@sha256:...".
// Only Docker Hub is supported: another registry needs its own endpoint.
func parseImageTag(value string) (imageTag, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.Contains(value, "${") {
		return imageTag{}, errNotAPin
	}
	var digest string
	if before, after, ok := strings.Cut(value, "@"); ok {
		value, digest = before, after
	}
	repository, tag := value, ""
	if before, after, ok := strings.Cut(value, ":"); ok && !strings.Contains(after, "/") {
		repository, tag = before, after
	}
	if tag == "" || tag == "latest" {
		return imageTag{}, fmt.Errorf("image %q pins no version tag", value)
	}

	registry := "docker.io"
	if first, rest, ok := strings.Cut(repository, "/"); ok && (strings.Contains(first, ".") || strings.Contains(first, ":")) {
		registry, repository = first, rest
	}
	if registry != "docker.io" {
		return imageTag{}, fmt.Errorf("image %q: only Docker Hub images are checked", value)
	}
	if !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	return imageTag{repository: repository, tag: tag, digest: digest}, nil
}

var (
	assetVersion  = regexp.MustCompile(`Datastar v(\d+\.\d+\.\d+)`)
	referenceTag  = regexp.MustCompile("tag `([^`]+)`")
	referenceRepo = regexp.MustCompile(`https://github\.com/([\w.-]+)/([\w.-]+)`)
)

// parseBundle reads the version of the vendored browser bundle.
func parseBundle(file, data string) ([]pin, error) {
	var pins []pin
	for i, line := range strings.Split(data, "\n") {
		match := assetVersion.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		p, err := newPin(file, i+1, "Datastar bundle", source{kind: sourceGitHub, name: "starfederation/datastar"}, "v"+match[1], "")
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	if len(pins) == 0 {
		return nil, fmt.Errorf("%s: the bundle README states no Datastar version", file)
	}
	return pins, nil
}

// parseReferenceTable reads the reference table. A row names a release only when
// it states a tag on a GitHub project; a row pinned to a commit alone has no
// release to follow, and a row that states no release is not a pin.
func parseReferenceTable(file, data string) ([]pin, error) {
	var pins []pin
	for i, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") {
			continue
		}
		columns := strings.Split(line, "|")
		if len(columns) < 5 {
			continue
		}
		project, url := strings.TrimSpace(columns[2]), strings.TrimSpace(columns[3])
		tagMatch := referenceTag.FindStringSubmatchIndex(project)
		if tagMatch == nil {
			continue
		}
		tag := project[tagMatch[2]:tagMatch[3]]
		repoMatch := referenceRepo.FindStringSubmatch(url)
		if repoMatch == nil {
			return nil, fmt.Errorf("%s:%d: tag %s is on %s, and only GitHub projects are checked", file, i+1, tag, url)
		}
		name := strings.TrimSuffix(strings.TrimSpace(project[:tagMatch[0]]), ",")
		repo := strings.TrimSuffix(repoMatch[1]+"/"+repoMatch[2], ".git")
		p, err := newPin(file, i+1, name, source{kind: sourceGitHub, name: repo}, tag, "")
		if err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, nil
}
