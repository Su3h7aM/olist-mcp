package main

import (
	"fmt"
	"strconv"
	"strings"
)

// version is a release identifier split into an optional prefix, the numeric
// parts and an optional suffix. "skill-v4.11.1" has prefix "skill-v" and parts
// 4.11.1; "18.7-alpine3.24" has parts 18.7 and suffix "-alpine3.24".
//
// Two versions describe the same line of releases only when the prefix, the
// suffix and the number of parts agree. The shape is part of the identity
// because a tag such as "3.24" or "19rc2" is not the release that "3.24.4" or
// "19.0" names, and because a project that publishes several product lines (an
// agent skill, a compiler, a CLI) tags them with different prefixes.
type version struct {
	prefix string
	parts  []int
	suffix string
}

// unstableMarkers mark a suffix that names a pre-release or a moving build. A
// pre-release is never the latest stable release (D0048).
var unstableMarkers = []string{"alpha", "beta", "rc", "pre", "dev", "snapshot", "nightly", "edge"}

// parseVersion splits s at the first number. It returns an error when s holds no
// number, when the digits are not dotted groups, or when the text before the
// number is not a release prefix (an empty string or one that ends in "v").
func parseVersion(s string) (version, error) {
	start := strings.IndexAny(s, "0123456789")
	if start < 0 {
		return version{}, fmt.Errorf("%q has no version number", s)
	}
	prefix := s[:start]
	if prefix != "" && !strings.HasSuffix(strings.ToLower(prefix), "v") {
		return version{}, fmt.Errorf("%q has no version prefix", s)
	}

	var parts []int
	rest := s[start:]
	for {
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end == 0 {
			return version{}, fmt.Errorf("%q has an empty version group", s)
		}
		n, err := strconv.Atoi(rest[:end])
		if err != nil {
			return version{}, fmt.Errorf("%q: %w", s, err)
		}
		parts = append(parts, n)
		rest = rest[end:]
		if !strings.HasPrefix(rest, ".") {
			break
		}
		rest = rest[1:]
	}
	return version{prefix: prefix, parts: parts, suffix: rest}, nil
}

func (v version) String() string {
	parts := make([]string, len(v.parts))
	for i, p := range v.parts {
		parts[i] = strconv.Itoa(p)
	}
	return v.prefix + strings.Join(parts, ".") + v.suffix
}

// part returns the i-th numeric group, and zero past the last group so that a
// shorter version compares like its longer form with zeros.
func (v version) part(i int) int {
	if i < len(v.parts) {
		return v.parts[i]
	}
	return 0
}

// compare orders a and b by their first precision numeric groups.
func compare(a, b version, precision int) int {
	for i := 0; i < precision; i++ {
		x, y := a.part(i), b.part(i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// compatible reports whether w names a release of the same line as v: the same
// prefix and suffix, and at least as many numeric groups. A pin never follows a
// coarser tag, so "3.24.4" ignores the date tag "20260805" and "18.7-alpine3.24"
// ignores the alias "19-alpine3.24"; a pin of "1.27" still sees "1.27.4".
func (v version) compatible(w version) bool {
	return linePrefix(v.prefix) == linePrefix(w.prefix) && v.suffix == w.suffix && len(w.parts) >= len(v.parts)
}

// linePrefix drops the trailing "v" of a release prefix, because a project
// writes its version with the tag prefix or without it: the mise pin "0.3.1118"
// and the release tag "v0.3.1118" name the same release, while "skill-v4.11.1"
// and "cli-v4.12.0" stay apart.
func linePrefix(prefix string) string {
	if strings.HasSuffix(prefix, "v") || strings.HasSuffix(prefix, "V") {
		return prefix[:len(prefix)-1]
	}
	return prefix
}

// stable reports whether the version is a stable release, not a pre-release.
func (v version) stable() bool {
	suffix := strings.ToLower(v.suffix)
	for _, marker := range unstableMarkers {
		if strings.Contains(suffix, marker) {
			return false
		}
	}
	return true
}

// newest returns the newest stable version among the candidates that is
// compatible with shape, compared at the precision of shape. It reports false
// when no candidate matches.
func newest(candidates []version, shape version) (version, bool) {
	var best version
	found := false
	for _, candidate := range candidates {
		if !candidate.stable() || !shape.compatible(candidate) {
			continue
		}
		if !found || compare(candidate, best, len(shape.parts)) > 0 {
			best, found = candidate, true
		}
	}
	return best, found
}
