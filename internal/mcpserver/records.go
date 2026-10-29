package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/store"
)

// defaultPageSize applies when a client omits limit.
const defaultPageSize = 50

type Mirror interface {
	List(context.Context, string, string, int, int) ([]store.Record, error)
}
type ListInput struct {
	Account  string `json:"account" jsonschema:"Account ID granted to this client"`
	Resource string `json:"resource" jsonschema:"One of produtos, contatos or pedidos"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100, default 50"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Zero-based record offset, default 0"`
}
type Item struct {
	ID         string `json:"id"`
	Payload    any    `json:"payload"`
	ObservedAt string `json:"observed_at"`
}

// CoverageInfo describes how much of a resource the mirror holds.
type CoverageInfo struct {
	Status        string `json:"status"`
	LastSuccessAt string `json:"last_success_at,omitempty"`
	Complete      bool   `json:"complete"`
}

type ListOutput struct {
	Account  string       `json:"account"`
	Resource string       `json:"resource"`
	Source   string       `json:"source"`
	Coverage CoverageInfo `json:"coverage"`
	Note     string       `json:"note,omitempty"`
	Items    []Item       `json:"items"`
}

// NewWithMirror registers the scoped read tools. The verified token must carry
// the server-side grant as Extra["accounts"] of type []string; tool arguments
// never widen it.
func NewWithMirror(db Mirror) (*mcp.Server, error) {
	return NewWithGateway(db, nil)
}

// NewWithGateway registers the scoped read tools with an optional on-demand
// Gateway for live Olist reads. A nil gateway keeps the mirror-only tools.
func NewWithGateway(db Mirror, gw Gateway) (*mcp.Server, error) {
	if db == nil {
		return nil, errors.New("mirror required")
	}
	readOnly, ok := db.(ReadStore)
	if !ok {
		return nil, errors.New("mirror must support single-record and coverage reads")
	}
	s := New()
	if err := addAccountToolsWithGateway(s, readOnly, gw); err != nil {
		return nil, err
	}
	mcp.AddTool(s, &mcp.Tool{Name: "list_records", Description: "Reads the local replica for a granted account; fast, but may lag and be incomplete until sync completes. Use search_records for live or filtered lookups."}, func(ctx context.Context, req *mcp.CallToolRequest, in ListInput) (*mcp.CallToolResult, ListOutput, error) {
		out := ListOutput{}
		if req.Extra == nil || req.Extra.TokenInfo == nil {
			return nil, out, errors.New("account access denied")
		}
		accounts, ok := req.Extra.TokenInfo.Extra["accounts"].([]string)
		if !ok || !slices.Contains(accounts, in.Account) {
			return nil, out, errors.New("account access denied")
		}
		if in.Resource != "produtos" && in.Resource != "contatos" && in.Resource != "pedidos" {
			return nil, out, errors.New("unsupported resource")
		}
		if in.Limit == 0 {
			in.Limit = defaultPageSize
		}
		if in.Limit < 1 || in.Limit > 100 || in.Offset < 0 {
			return nil, out, errors.New("invalid pagination")
		}
		rows, err := db.List(ctx, in.Account, in.Resource, in.Limit, in.Offset)
		if err != nil {
			return nil, out, errors.New("mirror query failed")
		}
		out.Account = in.Account
		out.Resource = in.Resource
		out.Source = string(SourceMirror)
		out.Coverage = coverageInfo(ctx, readOnly, in.Account, in.Resource)
		if !out.Coverage.Complete {
			out.Note = "The mirror is still being filled and results may be partial; use search_records for a live lookup."
		}
		out.Items = make([]Item, 0, len(rows))
		for _, r := range rows {
			var payload any
			if !json.Valid(r.Payload) {
				return nil, ListOutput{}, errors.New("invalid mirror record")
			}
			decoder := json.NewDecoder(bytes.NewReader(r.Payload))
			decoder.UseNumber()
			if err := decoder.Decode(&payload); err != nil {
				return nil, ListOutput{}, errors.New("invalid mirror record")
			}
			out.Items = append(out.Items, Item{r.RemoteID, payload, r.ObservedAt.Format("2006-01-02T15:04:05.999999999Z07:00")})
		}
		return nil, out, nil
	})
	return s, nil
}

// coverageInfo reads the mirror coverage for one resource. Missing coverage
// means the mirror has not synced it yet, so the read is pending and partial.
// Why: agents must know when list_records may omit records.
func coverageInfo(ctx context.Context, db ReadStore, account, resource string) CoverageInfo {
	cov, err := db.GetCoverage(ctx, account, resource)
	if err != nil {
		if errors.Is(err, store.ErrNoCoverage) {
			return CoverageInfo{Status: string(store.StatusPending), Complete: false}
		}
		return CoverageInfo{Status: string(store.StatusPending), Complete: false}
	}
	info := CoverageInfo{Status: string(cov.Status), Complete: cov.Status == store.StatusComplete}
	if !cov.LastSuccessAt.IsZero() {
		info.LastSuccessAt = cov.LastSuccessAt.UTC().Format(time.RFC3339Nano)
	}
	return info
}
