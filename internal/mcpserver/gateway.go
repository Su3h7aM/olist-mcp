package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Source says where a record came from.
type Source string

const (
	// SourceReplica is the local replica/cache; the record may lag Olist by up to
	// the sync interval.
	SourceReplica Source = "replica"
	// SourceOlist is a live read made for this request.
	SourceOlist Source = "olist"
)

// Errors a Gateway returns. The tools turn them into messages an agent can act on.
var (
	ErrNotFound = errors.New("record not found")
	// ErrNotConnected means Olist holds no credentials for the account, so a live
	// read is impossible until the owner connects it in the admin panel.
	ErrNotConnected = errors.New("account is not connected to Olist; the owner must connect it in the admin panel")
)

// RateLimitedError means Olist's quota for the account is used up. On-demand
// reads never sleep it out; the agent is told how long to wait.
type RateLimitedError struct{ RetryAfter time.Duration }

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("Olist rate limit reached for this account; retry in about %d seconds", int(e.RetryAfter.Round(time.Second).Seconds()))
}

// RecordResult is one record and where it came from.
type RecordResult struct {
	ID               string
	Payload          json.RawMessage
	ObservedAt       time.Time
	Source           Source
	ReplicaSaved     *bool
	ReplicaSaveError string
}

// Gateway is the on-demand path to Olist. Everything it does for an agent has
// priority over background sync, never sleeps out a rate limit, and saves what
// it fetched to the replica after the answer is ready, so an agent never waits
// for a database write. Account authorization is the caller's job: the tools
// check the token's grant before calling.
type Gateway interface {
	// Record returns one record. It reads the replica first and asks Olist when
	// the record is missing.
	Record(ctx context.Context, account, resource, id string) (RecordResult, error)
}
