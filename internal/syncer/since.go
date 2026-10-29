package syncer

import (
	"context"
	"net/url"
	"strconv"
	"time"
	_ "time/tzdata"

	"github.com/su3h7am/olist-mcp/internal/store" // Olist's clock is Brazilian; the zone must not depend on the host.
)

// Option adjusts one syncer pass.
type Option func(*options)

type options struct {
	since    time.Time
	resume   bool
	progress func(Progress)
}

// WithSince limits a pass to records Olist reports as changed at or after t.
// The zero time means everything.
func WithSince(t time.Time) Option { return func(o *options) { o.since = t } }

// WithResume skips the detail request for any record the mirror already holds.
// It is for finishing a first backfill that was interrupted: those rows came
// from the earlier attempt, so reading them again only repeats work. It must
// not be used once a full pass has completed, or edits would never be seen.
func WithResume() Option { return func(o *options) { o.resume = true } }

// WithProgress reports the running totals after every list page, every record
// saved and every record skipped. The callback runs on the sync goroutine, so
// it must be quick and must not block.
func WithProgress(fn func(Progress)) Option { return func(o *options) { o.progress = fn } }

func (o options) report(p Progress) {
	if o.progress != nil {
		o.progress(p)
	}
}

func newOptions(opts []Option) options {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// Getter is the part of the mirror that resume needs. A store that lacks it
// simply never skips.
type Getter interface {
	Get(ctx context.Context, account, resource, id string) (store.Record, error)
}

// stored reports whether resume applies and the mirror already holds the record.
func (o options) stored(ctx context.Context, db Writer, account, resource string, id int64) bool {
	if !o.resume {
		return false
	}
	g, ok := db.(Getter)
	if !ok {
		return false
	}
	_, err := g.Get(ctx, account, resource, strconv.FormatInt(id, 10))
	return err == nil
}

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
