// Package replicasync fetches Olist list and detail endpoints and hands each
// item to a replicaingest writer, recording progress per account.
package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// Source performs one authorized GET against Olist. *olist.LimitedReader
// satisfies it.
type Source interface {
	Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error)
}

// Writer persists one item into the replica for one account.
type Writer func(ctx context.Context, db *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error)

// Detail fetches one record by id and writes it.
type Detail struct {
	// PathTemplate contains "{id}", for example "/contatos/{id}".
	PathTemplate string
	// IDField is the JSON key of the id on the list item.
	IDField string
	Write   Writer
}

// Child marks an endpoint as per-parent: the engine runs it once for each
// stored parent record instead of paging one shared list.
type Child struct {
	// Parent is the parent endpoint Name whose stored replica rows supply ids.
	Parent string
	// IDField is the JSON key of the id on the parent item.
	IDField string
	// PathTemplate contains "{id}", for example "/produtos/{id}/custos".
	PathTemplate string
}

// Endpoint describes one list endpoint the replica fetches, in stage order.
type Endpoint struct {
	// Name is unique across endpoints; it is the sync_progress key.
	Name string
	// Stage orders the backfill: lower stages run first.
	Stage int
	// Path is the swagger path, for example "/contatos".
	Path string
	// Filter holds fixed query parameters; the engine adds paging keys.
	Filter url.Values
	// UpdatedFilter is the remote update query parameter; empty means immutable by assumption.
	UpdatedFilter string
	// UpdatedField and UpdatedColumn identify list and stored update times.
	UpdatedField  string
	UpdatedColumn string
	// Paged is true when the endpoint accepts limit and offset.
	Paged bool
	// Items names the JSON key that holds the array; empty when the body
	// is the array itself.
	Items string
	// Single is true when the 200 body is one JSON object for one record
	// (for example /info or /categorias/todas). The engine writes the whole
	// body as one item and does not page.
	Single bool
	Write  Writer
	// Detail is nil when the endpoint has no documented detail.
	Detail *Detail
	// Child is nil for top-level lists; set for per-parent endpoints.
	Child *Child
}
