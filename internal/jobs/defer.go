package jobs

import (
	"errors"
	"math"
	mathrand "math/rand/v2"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	// deferDelay is the pause before a deferred job runs again when the end of
	// its wait is unknown.
	deferDelay = 15 * time.Second
	// deferJitter spreads the jobs that wait for the end of the same block.
	deferJitter = 5 * time.Second
)

// ErrDeferred tells the runner that the handler cannot continue now, for a
// reason that is not a failure. The runner releases the job, keeps its attempts
// and runs it again later.
var ErrDeferred = telemetry.NewCause("job deferred")

// Deferral is an ErrDeferred that can say when the job can continue.
type Deferral struct {
	// Block is the time that remains of an Olist limit block of the account. It
	// is zero without a known block.
	Block time.Duration
	// Wait is the known time until the budget of the account allows the next
	// request. It is zero when that time is unknown.
	Wait time.Duration
}

func (d *Deferral) Error() string { return ErrDeferred.Error() }

func (d *Deferral) Unwrap() error { return ErrDeferred }

// Reason says why the job waits, in fixed words for a log line.
func (d *Deferral) Reason() string {
	if d.Block > 0 {
		return "Olist limit block"
	}
	return "account budget wait"
}

// delay is the time until the released job runs again.
func (d *Deferral) delay() time.Duration {
	if wait := max(d.Block, d.Wait); wait > 0 {
		// The jitter must not overflow the longest wait into a negative delay.
		return wait + min(mathrand.N(deferJitter), math.MaxInt64-wait)
	}
	return deferDelay
}

// deferralOf returns the Deferral of an error that matches ErrDeferred.
func deferralOf(err error) *Deferral {
	if deferral, ok := errors.AsType[*Deferral](err); ok {
		return deferral
	}
	return &Deferral{}
}
