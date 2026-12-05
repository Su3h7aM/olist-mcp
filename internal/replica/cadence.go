package replica

import "time"

// Cadence is the sync policy of one resource. The values are static policy, so
// they live in code and need no migration. Each synced resource takes one of
// the class presets below.
type Cadence struct {
	// List is the time from the end of one list run to the start of the next.
	List time.Duration
	// Full is the time between full sweeps of a resource with an update
	// filter. 0 makes every run a full sweep.
	Full time.Duration
	// Fresh is the maximum list age that the mirror serves and the dashboard
	// shows as current. It is at least two List periods, leaving time for a run.
	Fresh time.Duration
	// DetailRound is the age after which a stored detail is due for a check.
	// 0 keeps pending details only.
	DetailRound time.Duration
}

const cadenceDay = 24 * time.Hour

var (
	// cadenceChanges: hot resources with an update filter. Incremental runs
	// read the changes, and a daily full sweep finds deletions.
	cadenceChanges = Cadence{List: 15 * time.Minute, Full: cadenceDay, Fresh: time.Hour, DetailRound: 7 * cadenceDay}
	// cadenceOpen: hot resources with no usable update filter.
	cadenceOpen = Cadence{List: 30 * time.Minute, Fresh: time.Hour, DetailRound: 7 * cadenceDay}
	// cadenceDocuments: documents that the mirror does not serve.
	cadenceDocuments = Cadence{List: 6 * time.Hour, Fresh: 12 * time.Hour, DetailRound: 14 * cadenceDay}
	// cadenceReference: reference data that changes rarely. Dependencies load
	// missing references when a detail route exists.
	cadenceReference = Cadence{List: cadenceDay, Fresh: 2 * cadenceDay, DetailRound: 30 * cadenceDay}
	// cadenceWalk: child lists with one call per parent. They keep pending
	// details only.
	cadenceWalk = Cadence{List: cadenceDay, Fresh: 2 * cadenceDay}
)

// NextList gives the start of the next list run after a run that completed.
func (c Cadence) NextList(completed time.Time) time.Time {
	return completed.Add(c.List)
}

// FullDue reports whether a resource with an update filter must run a full
// sweep instead of an incremental run.
func (c Cadence) FullDue(lastFull, now time.Time) bool {
	return now.Sub(lastFull) >= c.Full
}

// Freshness gives the age of the last complete list observation, and whether
// the mirror serves that list.
func (r Resource) Freshness(now time.Time, observedAt *time.Time) (time.Duration, bool) {
	if observedAt == nil {
		return 0, false
	}
	age := max(now.Sub(*observedAt), 0)
	return age, r.Cadence.Fresh > 0 && age <= r.Cadence.Fresh
}
