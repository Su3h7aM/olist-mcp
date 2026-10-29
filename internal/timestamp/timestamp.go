// Package timestamp is the one place that decides how instants are written to
// storage and shown to people: RFC 3339 in America/Sao_Paulo, so every value
// carries its local wall-clock time and its explicit offset, for example
// 2026-10-29T17:45:30-03:00.
package timestamp

import (
	"time"

	_ "time/tzdata"
)

// Zone is America/Sao_Paulo. The zone is loaded from the embedded tz database
// so historical offsets are correct, and it cannot fail to load because the
// tzdata import is compiled into the binary.
var Zone = mustLoadZone("America/Sao_Paulo")

// Format renders t in Zone as RFC 3339 without fractional seconds. Dropping
// the fraction keeps stored text fixed-width, so within one offset string order
// matches time order.
func Format(t time.Time) string {
	return t.In(Zone).Format(time.RFC3339)
}

func mustLoadZone(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic("timestamp: load zone " + name + ": " + err.Error())
	}
	return location
}
