package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"
)

// The exit codes of the check. A caller tells "a pin is behind" from "the check
// could not finish" without reading the output.
const (
	exitCurrent    = 0
	exitBehind     = 1
	exitIncomplete = 2
)

// verdict is the outcome of one pin.
type verdict struct {
	current string // the pin as written
	latest  string // the latest stable release, in the same form
	behind  bool   // the latest release is newer than the pin
	skip    string // the reason there is nothing to compare, empty otherwise
}

// finding is one pin behind the latest stable release.
type finding struct {
	name    string
	file    string
	line    int
	current string
	latest  string
}

// skipped is one pin with no release to compare.
type skipped struct {
	name    string
	file    string
	line    int
	version string
	reason  string
}

// run reports every pin that is behind and returns the exit code.
func run(stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	pins, err := collectPins(".")
	if err != nil {
		fmt.Fprintf(stderr, "outdated: cannot read the pins: %v\n", err)
		return exitIncomplete
	}
	if len(pins) == 0 {
		fmt.Fprintf(stderr, "outdated: no pin found; the check would report nothing\n")
		return exitIncomplete
	}

	var modules []string
	for _, p := range pins {
		if p.source.kind == sourceModule {
			modules = append(modules, p.source.name)
		}
	}
	latest, err := moduleLatest(ctx, ".", modules)
	if err != nil {
		fmt.Fprintf(stderr, "outdated: %v\n", err)
		return exitIncomplete
	}

	f := newFetcher()
	var findings []finding
	var skips []skipped
	var errs []error
	for _, p := range pins {
		result, err := f.verdict(ctx, p, latest)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s:%d: %s: %w", p.file, p.line, p.name, err))
			continue
		}
		switch {
		case result.behind:
			findings = append(findings, finding{name: p.name, file: p.file, line: p.line, current: result.current, latest: result.latest})
		case result.skip != "":
			skips = append(skips, skipped{name: p.name, file: p.file, line: p.line, version: p.raw, reason: result.skip})
		}
	}
	return report(stdout, stderr, len(pins), findings, skips, errs)
}

// verdict finds the latest stable release of the thing one pin holds. Module
// pins read their answer from the one `go list -m -u` result.
func (f *fetcher) verdict(ctx context.Context, p pin, modules map[string]version) (verdict, error) {
	switch p.source.kind {
	case sourceModule:
		newest, ok := modules[p.source.name]
		if !ok {
			return verdict{}, fmt.Errorf("go list -m -u did not report this module")
		}
		// Go already decided that this version is newer; its comparison also
		// covers a pseudo-version, which has no release shape.
		return p.againstVersion(newest), nil
	case sourceGoToolchain:
		candidates, err := f.goToolchain(ctx)
		if err != nil {
			return verdict{}, err
		}
		return p.against(candidates), nil
	case sourceGitHub:
		candidates, err := f.githubVersions(ctx, p.source.name)
		if err != nil {
			return verdict{}, err
		}
		if len(candidates) == 0 {
			return verdict{skip: "no release or tag"}, nil
		}
		return p.against(candidates), nil
	case sourceDockerHub:
		return f.imageVerdict(ctx, p)
	}
	return verdict{}, fmt.Errorf("unknown release source")
}

// against is the verdict of a pin compared with the newest compatible release
// among candidates.
func (p pin) against(candidates []version) verdict {
	latest, ok := newest(candidates, p.version)
	if !ok {
		return verdict{skip: "no comparable stable release"}
	}
	return p.againstVersion(latest)
}

// againstVersion is the verdict of a pin compared with one release. It compares
// at the precision of the pin, so the go directive (major.minor) does not follow
// patch releases of the toolchain.
func (p pin) againstVersion(latest version) verdict {
	if compare(latest, p.version, len(p.version.parts)) > 0 {
		return verdict{current: p.raw, latest: latest.String(), behind: true}
	}
	return verdict{current: p.raw, latest: p.raw}
}

// imageVerdict compares an image pin by tag and then by digest: a tag that
// points at a rebuilt manifest is behind too.
func (f *fetcher) imageVerdict(ctx context.Context, p pin) (verdict, error) {
	tags, err := f.dockerTags(ctx, p.source.name)
	if err != nil {
		return verdict{}, err
	}
	candidates := make([]version, 0, len(tags))
	for _, tag := range tags {
		candidates = append(candidates, tag.version)
	}
	result := p.against(candidates)
	if result.behind {
		return result, nil
	}
	if result.skip != "" || p.digest == "" {
		return result, nil
	}

	digest, err := f.dockerDigest(ctx, p.source.name, p.raw)
	if err != nil {
		return verdict{}, err
	}
	if digest != p.digest {
		return verdict{current: p.raw + "@" + p.digest, latest: digest, behind: true}, nil
	}
	return result, nil
}

// report prints the findings, the pins without a release, and the summary.
func report(stdout, stderr io.Writer, total int, findings []finding, skips []skipped, errs []error) int {
	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	for _, f := range findings {
		fmt.Fprintf(table, "behind\t%s\t%s -> %s\t%s:%d\n", f.name, f.current, f.latest, f.file, f.line)
	}
	for _, s := range skips {
		fmt.Fprintf(table, "skip\t%s\t%s\t%s:%d\t%s\n", s.name, s.version, s.file, s.line, s.reason)
	}
	table.Flush()

	if len(skips) > 0 {
		fmt.Fprintf(stdout, "outdated: %d %s without a release to compare\n", len(skips), pinsWord(len(skips)))
	}
	for _, err := range errs {
		fmt.Fprintf(stderr, "outdated: %v\n", err)
	}
	if len(errs) > 0 {
		fmt.Fprintf(stderr, "outdated: the check is incomplete; fix the errors above and run it again\n")
		return exitIncomplete
	}
	if len(findings) > 0 {
		fmt.Fprintf(stdout, "outdated: %d of %d pins behind the latest stable release\n", len(findings), total-len(skips))
		return exitBehind
	}
	fmt.Fprintf(stdout, "outdated: all %d pins are current\n", total-len(skips))
	return exitCurrent
}

// pinsWord spells the word after a count.
func pinsWord(n int) string {
	if n == 1 {
		return "pin"
	}
	return "pins"
}
