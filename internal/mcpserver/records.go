package mcpserver

import (
	"context"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// defaultPageSize applies when a client omits limit.
const defaultPageSize = 50

type ListInput struct {
	Account  string `json:"account,omitempty" jsonschema:"Account ID granted to this client; omit it when the token grants exactly one account (see list_accounts)"`
	Resource string `json:"resource" jsonschema:"One of produtos, contatos or pedidos"`
	Expand   bool   `json:"expand,omitempty" jsonschema:"Resolve foreign-key references to current related records; default false"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100, default 50"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Zero-based record offset, default 0"`
}

type Item struct {
	ID         string `json:"id"`
	Payload    any    `json:"payload"`
	ObservedAt string `json:"observed_at"`
}

// CoverageInfo describes how much of a resource the replica holds.
type CoverageInfo struct {
	Status        string `json:"status"`
	LastSuccessAt string `json:"last_success_at,omitempty"`
	Complete      bool   `json:"complete"`
}

type ListOutput struct {
	Account    string       `json:"account"`
	Resource   string       `json:"resource"`
	Source     string       `json:"source"`
	Coverage   CoverageInfo `json:"coverage"`
	Note       string       `json:"note,omitempty"`
	Items      []Item       `json:"items"`
	Total      *int         `json:"total,omitempty"`
	Offset     int          `json:"offset"`
	Limit      int          `json:"limit"`
	HasMore    bool         `json:"has_more"`
	NextOffset *int         `json:"next_offset,omitempty"`
}

// listRecordsDescription says what the tool reads and how to call it.

const listRecordsDescription = `Read one page from SQLite for a granted account; results may be incomplete until sync completes. expand=false (default) returns the Olist response shape with foreign keys as IDs only. expand=true resolves foreign-key references into related records, fetching missing references from Olist and saving them first; references Olist cannot return remain IDs and are marked unresolved. Resolved data is the current replica value, not the snapshot when the parent was created. Callers cannot pick fields. Reads use SQLite first and fall back to Olist only for missing records. resource is one of produtos, contatos, pedidos.`

func listRecordsInputSchema() (any, error) {
	return inputSchema[ListInput](func(s *jsonschema.Schema) {
		setEnum(s, "resource", publicResources...)
		setBounds(s, "limit", floatPtr(1), floatPtr(100))
		setBounds(s, "offset", floatPtr(0), nil)
	})
}

// NewWithReplica registers the scoped read tools. The verified token must carry
// the server-side grant as Extra["accounts"] of type []string; tool arguments
// never widen it.
func NewWithReplica(reader ReplicaReader) (*mcp.Server, error) {
	return NewWithGateway(reader, nil)
}

// NewWithGateway registers the scoped read tools with an optional on-demand
// Gateway for live Olist reads. A nil gateway keeps the replica-only tools.
func NewWithGateway(reader ReplicaReader, gw Gateway) (*mcp.Server, error) {
	if reader == nil {
		return nil, errors.New("replica reader required")
	}
	s := New()
	if err := addAccountToolsWithGateway(s, reader, gw); err != nil {
		return nil, err
	}
	schema, err := listRecordsInputSchema()
	if err != nil {
		return nil, err
	}
	mcp.AddTool(s, &mcp.Tool{Name: "list_records", Description: listRecordsDescription, Annotations: toolAnnotations(true), InputSchema: schema}, listRecords(reader))
	return s, nil
}

func listRecords(reader ReplicaReader) func(context.Context, *mcp.CallToolRequest, ListInput) (*mcp.CallToolResult, ListOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in ListInput) (*mcp.CallToolResult, ListOutput, error) {
		out := ListOutput{}
		account, err := resolveAccount(req, in.Account)
		if err != nil {
			return nil, out, err
		}
		if _, err := parseResource(in.Resource); err != nil {
			return nil, out, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = defaultPageSize
		}
		if limit < 1 || limit > 100 || in.Offset < 0 {
			return nil, out, errors.New("invalid pagination")
		}
		page, err := reader.Page(ctx, account, in.Resource, in.Expand, limit, in.Offset)
		if err != nil {
			return nil, out, errors.New("replica query failed")
		}
		out.Account = account
		out.Resource = in.Resource
		out.Source = string(SourceReplica)
		out.Coverage = coverageInfo(ctx, reader, account, in.Resource)
		if !out.Coverage.Complete {
			out.Note = "The replica is still being filled and results may be partial."
		}
		out.Offset = in.Offset
		out.Limit = limit
		out.HasMore = page.HasMore
		if page.HasMore {
			next := in.Offset + len(page.Items)
			out.NextOffset = &next
		}
		out.Items = make([]Item, 0, len(page.Items))
		for _, row := range page.Items {
			out.Items = append(out.Items, Item{ID: row.RemoteID, Payload: row.Fields, ObservedAt: formatObservedString(row.ObservedAt)})
		}
		return nil, out, nil
	}
}

// coverageInfo reads the replica coverage for one resource. A coverage query
// failure falls back to pending so one unreadable progress row does not hide
// the records that did read.
// Why: agents must know when list_records may omit records.
func coverageInfo(ctx context.Context, reader ReplicaReader, account, resource string) CoverageInfo {
	cov, err := reader.Coverage(ctx, account, resource)
	if err != nil {
		return CoverageInfo{Status: "pending", Complete: false}
	}
	info := CoverageInfo{Status: cov.Status, Complete: cov.Complete}
	if cov.LastSuccessAt != "" {
		info.LastSuccessAt = formatObservedString(cov.LastSuccessAt)
	}
	return info
}
