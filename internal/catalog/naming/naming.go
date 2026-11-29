// Package naming checks the syntax of Gateway identifiers.
package naming

import "regexp"

var slug = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Slug reports whether name is lowercase ASCII snake_case (D0063).
func Slug(name string) bool {
	return slug.MatchString(name)
}
