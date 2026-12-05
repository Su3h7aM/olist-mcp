package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func TestClassifyRequest(t *testing.T) {
	answer := func(status int) *olist.Response { return &olist.Response{Status: status} }
	// The shape of a failure of the sync lane of the proxy.
	failed := func(status int, cause error) error {
		return &telemetry.Failure{Status: status, Cause: telemetry.WrapCause("Olist read failed", cause)}
	}
	refused := errors.New("fictional refusal")
	for _, tc := range []struct {
		name string
		res  *olist.Response
		err  error
		want requestOutcome
	}{
		{"success", answer(http.StatusOK), nil, requestServed},
		{"missing record", answer(http.StatusNotFound), nil, requestServed},
		{"refused record", answer(http.StatusForbidden), nil, requestServed},
		{"rejected request", answer(http.StatusBadRequest), nil, requestServed},
		{"server error response", answer(http.StatusBadGateway), nil, requestUnserved},
		{"server error failure", nil, failed(http.StatusServiceUnavailable, refused), requestUnserved},
		{"transport", nil, failed(0, fmt.Errorf("fictional: %w", olist.ErrTransport)), requestUnserved},
		{"timeout", nil, failed(0, olist.ErrTimeout), requestUnserved},
		{"broken body", nil, failed(http.StatusOK, olist.ErrTransport), requestUnserved},
		{"rejected token", nil, failed(http.StatusUnauthorized, refused), requestServed},
		{"rate limit response", answer(http.StatusTooManyRequests), nil, requestSilent},
		{"rate limit failure", nil, failed(http.StatusTooManyRequests, refused), requestSilent},
		{"budget wait", nil, failed(http.StatusServiceUnavailable, &jobs.Deferral{}), requestSilent},
		{"account pause", nil, failed(0, jobs.ErrPauseAccount), requestSilent},
		{"stop", nil, context.Canceled, requestSilent},
		{"no token", nil, failed(0, refused), requestSilent},
	} {
		if got := classifyRequest(tc.res, tc.err); got != tc.want {
			t.Errorf("%s: outcome = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestOutageCountsUnservedRequestsAcrossLeases(t *testing.T) {
	var state outageState
	lease := func(outcomes ...requestOutcome) {
		var streak requestStreak
		for _, outcome := range outcomes {
			streak.observe(outcome)
		}
		state = streak.after(state)
	}
	for range outageThreshold - 1 {
		lease(requestUnserved, requestSilent)
	}
	if state.active() {
		t.Fatalf("outage below the threshold: %+v", state)
	}
	lease(requestUnserved)
	if !state.active() || state.Failures != outageThreshold {
		t.Fatalf("no outage at the threshold: %+v", state)
	}
	lease(requestSilent)
	if state != (outageState{Failures: outageThreshold}) {
		t.Fatalf("a silent lease changed the outage: %+v", state)
	}
	lease(requestUnserved, requestServed, requestUnserved)
	if state != (outageState{Failures: 1}) {
		t.Fatalf("a served request did not restart the count: %+v", state)
	}
	lease(requestServed)
	if state != (outageState{}) {
		t.Fatalf("a served request did not reset the outage: %+v", state)
	}
	lease(requestUnserved)
	lease()
	if state != (outageState{}) {
		t.Fatalf("a lease without a request kept the outage: %+v", state)
	}
}

func TestOutageDelayDoublesToItsCap(t *testing.T) {
	for probes, limit := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		delay := outageState{Failures: outageThreshold + probes}.delay()
		if delay < limit/2 || delay > limit {
			t.Errorf("probe %d: delay %v, want %v to %v", probes, delay, limit/2, limit)
		}
	}
	if delay := (outageState{Failures: 1 << 30}).delay(); delay > 30*time.Minute {
		t.Errorf("a long outage passed the cap: %v", delay)
	}
}

func TestOutageRetryNeedsAnUnservedFailure(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	active := Checkpoint{Outage: outageState{Failures: outageThreshold}}
	upstream := &telemetry.Failure{Status: http.StatusBadGateway}
	for _, tc := range []struct {
		name   string
		streak requestStreak
		err    error
		state  Checkpoint
		waits  bool
	}{
		{"failed probe", requestStreak{seen: true, unserved: 1}, upstream, active, true},
		{"third failure", requestStreak{seen: true, unserved: 1}, upstream, Checkpoint{Outage: outageState{Failures: outageThreshold - 1}}, true},
		{"first failure", requestStreak{seen: true, unserved: 1}, upstream, Checkpoint{}, false},
		{"served then failed", requestStreak{seen: true, served: true, unserved: 1}, upstream, active, false},
		{"failure without a request", requestStreak{}, upstream, active, false},
		{"database failure after failed request", requestStreak{seen: true, unserved: 1}, errors.New("fictional database failure"), active, false},
	} {
		s := cycle{now: func() time.Time { return now }, requests: tc.streak}
		if got := s.outageRetry(tc.state, tc.err); got.After(now) != tc.waits {
			t.Errorf("%s: retry = %v, want wait %t", tc.name, got, tc.waits)
		}
	}
}

func TestCheckpointKeepsTheOutage(t *testing.T) {
	s := cycle{requests: requestStreak{seen: true, unserved: 1}}
	body, err := s.encodeProgress(Checkpoint{Outage: outageState{Failures: 2}})
	if err != nil {
		t.Fatal(err)
	}
	var stored Checkpoint
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Outage != (outageState{Failures: 3}) {
		t.Fatalf("stored outage = %+v", stored.Outage)
	}
}
