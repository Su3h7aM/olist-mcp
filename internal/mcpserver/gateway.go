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

// SearchFilters are the live search criteria agents may use. Each resource
// accepts the subset that Olist's list endpoint documents; the Gateway rejects
// a filter the resource does not support with an error naming it.
//
//	produtos: Name, Code (SKU), Status (A, I or E), UpdatedSince
//	contatos: Name, Code, TaxID (CPF/CNPJ), Email, Status, UpdatedSince
//	pedidos:  Number, Name (customer), Code (customer code), TaxID, Status
//	          (Olist's numeric situation), DateFrom, DateTo, UpdatedSince
//
// Dates are YYYY-MM-DD for DateFrom and DateTo and "YYYY-MM-DD HH:MM:SS"
// (São Paulo time) for UpdatedSince.
type SearchFilters struct {
	Name         string
	Code         string
	TaxID        string
	Email        string
	Number       int
	Status       string
	DateFrom     string
	DateTo       string
	UpdatedSince string
}

// SearchQuery asks Olist directly for records matching Filters.
type SearchQuery struct {
	Resource    string
	Filters     SearchFilters
	Limit       int // 1 to MaxSearchLimit
	Offset      int
	NewestFirst bool
	// Details fetches each match in full (one Olist read each, saved to the
	// replica). Without it the items are Olist's list summaries and are not saved.
	Details bool
}

// MaxSearchLimit bounds a live search, because each match may cost a read.
const MaxSearchLimit = 25

// SearchResult is one page of live matches. Total is the size of the whole
// result set as Olist reports it.
type SearchResult struct {
	Items  []RecordResult
	Total  int
	Offset int
	// Note is empty for a complete page. It explains a short one, for example
	// that Olist's rate limit stopped the search after some matches.
	Note string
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
	// Search queries Olist live.
	Search(ctx context.Context, account string, q SearchQuery) (SearchResult, error)
}
