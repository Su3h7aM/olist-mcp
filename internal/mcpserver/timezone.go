package mcpserver

import "time"

// brasilia is America/Sao_Paulo. Brazil has had no daylight saving time since
// 2019, so the zone is UTC-3 all year. A fixed zone keeps output independent of
// the system tz database.
var brasilia = time.FixedZone("America/Sao_Paulo", -3*60*60)

// formatBrasilia renders t as RFC 3339 in America/Sao_Paulo time, for example
// 2026-10-29T17:45:30-03:00.
func formatBrasilia(t time.Time) string {
	return t.In(brasilia).Format(time.RFC3339)
}
