package syncer

import (
	"net/url"
	"time"
	_ "time/tzdata" // Olist's clock is Brazilian; the zone must not depend on the host.
)

// olistZone is the wall clock Olist uses for its date filters.
var olistZone = mustZone("America/Sao_Paulo")

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// withChangedSince adds Olist's change filter to a list query. A zero since adds
// nothing, which lists every record. The filter has no zone in its format, so
// the time is written in Brazilian local time: that is the earlier reading, and
// if Olist read it as UTC instead the query would only reach further back and
// return a few extra records, never miss one.
func withChangedSince(query url.Values, param string, since time.Time) url.Values {
	if !since.IsZero() {
		query.Set(param, since.In(olistZone).Format("2006-01-02 15:04:05"))
	}
	return query
}
