package jobs

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func TestDeferralDelayFollowsAKnownBlock(t *testing.T) {
	unknown := deferralOf(fmt.Errorf("fictional wait: %w", ErrDeferred))
	if got := unknown.delay(); got != deferDelay || unknown.Reason() != "account budget wait" {
		t.Errorf("unknown end: delay %s, reason %q", got, unknown.Reason())
	}
	wrapped := fmt.Errorf("fictional wait: %w", &Deferral{Block: time.Hour})
	if !errors.Is(wrapped, ErrDeferred) || telemetry.CauseText(wrapped) != ErrDeferred.Error() {
		t.Fatalf("deferral does not match ErrDeferred: %v", wrapped)
	}
	known := deferralOf(wrapped)
	if known.Reason() != "Olist limit block" {
		t.Errorf("known block: reason %q", known.Reason())
	}
	for range 100 {
		if got := known.delay(); got < time.Hour || got >= time.Hour+deferJitter {
			t.Fatalf("known block: delay %s", got)
		}
	}
	paced := deferralOf(&Deferral{Wait: time.Minute})
	if got := paced.delay(); got < time.Minute || got >= time.Minute+deferJitter || paced.Reason() != "account budget wait" {
		t.Errorf("known budget wait: delay %s, reason %q", got, paced.Reason())
	}
	for range 100 {
		endless := &Deferral{Wait: math.MaxInt64}
		if got := endless.delay(); got < math.MaxInt64-deferJitter {
			t.Fatalf("longest wait: delay %s", got)
		}
	}
}
