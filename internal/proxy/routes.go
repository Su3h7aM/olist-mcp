package proxy

import (
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Set OLIST_SPEC to a local copy of the canonical document (docs/olist-api.md).
//go:generate go run ./routegen -spec $OLIST_SPEC -out routes.txt

//go:embed routes.txt
var routeData string

// idSegment marks a template segment that is a parameter. A literal segment is
// never empty.
const idSegment = ""

// maxIDLength is the number of digits of the largest 64-bit identifier.
const maxIDLength = 20

var literalSegment = regexp.MustCompile(`^[a-z0-9-]+$`)

// routeList is the allowlist.
type routeList []route

// route is one path template and its segments.
type route struct {
	template string
	segments []string
}

// parseRoutes reads one path template for each line, such as
// "/pedidos/{idPedido}". It skips empty lines and lines that start with "#".
func parseRoutes(data string) (routeList, error) {
	var routes routeList
	for line := range strings.Lines(data) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		path, rooted := strings.CutPrefix(line, "/")
		segments := strings.Split(path, "/")
		for i, s := range segments {
			switch {
			case len(s) > 2 && strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
				segments[i] = idSegment
			case !rooted || !literalSegment.MatchString(s):
				return nil, fmt.Errorf("proxy: invalid route template %q", line)
			}
		}
		routes = append(routes, route{template: line, segments: segments})
	}
	if len(routes) == 0 {
		return nil, errors.New("proxy: the route allowlist is empty")
	}
	return routes, nil
}

// match returns the template of the route that an escaped path, with its first
// slash, matches segment by segment. A literal must be equal and a parameter
// must be digits, so no encoded character, dot segment or empty segment can
// match.
func (l routeList) match(path string) (template string, ok bool) {
	path, rooted := strings.CutPrefix(path, "/")
	if !rooted {
		return "", false
	}
	segments := strings.Split(path, "/")
	i := slices.IndexFunc(l, func(r route) bool {
		return slices.EqualFunc(r.segments, segments, func(want, got string) bool {
			if want == idSegment {
				return isID(got)
			}
			return want == got
		})
	})
	if i < 0 {
		return "", false
	}
	return l[i].template, true
}

func isID(s string) bool {
	return len(s) >= 1 && len(s) <= maxIDLength &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}
