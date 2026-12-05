package replica

import (
	"time"
	_ "time/tzdata"
)

var brasilia = func() *time.Location {
	location, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return location
}()

// FormatUpdate formats the update filter in the business time zone.
func (spec ResourceSpec) FormatUpdate(t time.Time) string {
	return t.In(brasilia).Format(spec.UpdateLayout)
}
