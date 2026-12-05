package sync

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
)

// outageThreshold is the number of requests in sequence that Olist must fail to
// serve before the job waits for an outage.
const outageThreshold = 3

// outageBackoff is the wait of a whole job during an outage. Its jitter keeps
// the jobs that failed together from probing together.
var outageBackoff = retry.Policy{BaseDelay: time.Minute, MaxDelay: 30 * time.Minute}

type requestOutcome int

const (
	// requestSilent says nothing about Olist: the request did not get there, or
	// the answer only limits the account.
	requestSilent requestOutcome = iota
	requestServed
	requestUnserved
)

// classifyRequest tells an outage (a 5xx status, a transport failure or a
// timeout) from an answer of Olist, which can also be a refusal of one record.
func classifyRequest(res *olist.Response, err error) requestOutcome {
	if errors.Is(err, context.Canceled) || errors.Is(err, jobs.ErrDeferred) || errors.Is(err, jobs.ErrPauseAccount) {
		return requestSilent
	}
	// The status is on the response, or on the failure that replaced it.
	status := func(match func(int) bool) bool {
		return res != nil && match(res.Status) || hasStatus(err, match)
	}
	switch {
	case status(func(code int) bool { return code == http.StatusTooManyRequests }):
		return requestSilent
	case errors.Is(err, olist.ErrTransport), errors.Is(err, olist.ErrTimeout),
		status(func(code int) bool { return code >= http.StatusInternalServerError }):
		return requestUnserved
	case status(func(code int) bool { return code > 0 }):
		return requestServed
	}
	return requestSilent
}

// requestStreak is what the requests of one lease say about Olist.
type requestStreak struct {
	seen     bool
	served   bool
	unserved int // since the last served request of the lease
}

func (r *requestStreak) observe(outcome requestOutcome) {
	switch outcome {
	case requestServed:
		*r = requestStreak{served: true}
	case requestUnserved:
		r.unserved++
	}
	r.seen = true
}

// after returns the outage state of a job once the requests of this lease count.
func (r requestStreak) after(state outageState) outageState {
	if r.served || !r.seen {
		state = outageState{}
	}
	state.Failures += r.unserved
	return state
}

// outageState is what a job checkpoint keeps between leases.
type outageState struct {
	// Failures counts the requests that Olist did not serve since the last one
	// that it served.
	Failures int `json:",omitempty"`
}

func (o outageState) active() bool { return o.Failures >= outageThreshold }

// delay is the wait of the job before its next probe of an active outage.
func (o outageState) delay() time.Duration {
	return outageBackoff.Backoff(o.Failures-outageThreshold+1, nil)
}

// outageRetry returns when the job runs again if the failure of this lease
// shows an outage, and the zero time otherwise.
func (s *cycle) outageRetry(state Checkpoint, failure error) time.Time {
	outage := s.requests.after(state.Outage)
	if s.requests.unserved == 0 || !outage.active() || classifyRequest(nil, failure) != requestUnserved {
		return time.Time{}
	}
	return s.now().UTC().Add(outage.delay())
}
