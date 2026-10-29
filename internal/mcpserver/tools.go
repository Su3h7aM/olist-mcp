package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/store"
)

// ReadStore is the read-only mirror surface used by the account tools.
type ReadStore interface {
	List(context.Context, string, string, int, int) ([]store.Record, error)
	Get(context.Context, string, string, string) (store.Record, error)
	GetCoverage(context.Context, string, string) (store.Coverage, error)
}

// RecordOutput is the envelope for one record.
type RecordOutput struct {
	Account    string `json:"account"`
	Resource   string `json:"resource"`
	ID         string `json:"id"`
	Payload    any    `json:"payload"`
	ObservedAt string `json:"observed_at"`
	Source     string `json:"source"`
}

// ResourceStatus is the sync state of one resource within an account.
type ResourceStatus struct {
	Resource      string `json:"resource"`
	Status        string `json:"status"`
	SyncClass     string `json:"sync_class"`
	LastSuccessAt string `json:"last_success_at"`
	Cursor        string `json:"cursor"`
}

// SyncStatusOutput lists every mirrored resource for one account.
type SyncStatusOutput struct {
	Account   string           `json:"account"`
	Resources []ResourceStatus `json:"resources"`
}

type getRecordInput struct {
	Account  string `json:"account" jsonschema:"Account ID granted to this client"`
	Resource string `json:"resource" jsonschema:"One of produtos, contatos or pedidos"`
	ID       string `json:"id" jsonschema:"Remote record ID"`
	Refresh  bool   `json:"refresh,omitempty" jsonschema:"When true, re-read the record live from Olist even if the mirror has it"`
}

type syncStatusInput struct {
	Account string `json:"account" jsonschema:"Account ID granted to this client"`
}

type searchRecordsInput struct {
	Account      string `json:"account" jsonschema:"Account ID granted to this client"`
	Resource     string `json:"resource" jsonschema:"One of produtos, contatos or pedidos"`
	Name         string `json:"name,omitempty" jsonschema:"Name filter"`
	Code         string `json:"code,omitempty" jsonschema:"SKU or customer code filter"`
	TaxID        string `json:"tax_id,omitempty" jsonschema:"CPF/CNPJ filter"`
	Email        string `json:"email,omitempty" jsonschema:"Email filter"`
	Number       int    `json:"number,omitempty" jsonschema:"Order number filter (pedidos only)"`
	Status       string `json:"status,omitempty" jsonschema:"Status filter"`
	DateFrom     string `json:"date_from,omitempty" jsonschema:"Start date YYYY-MM-DD (pedidos only)"`
	DateTo       string `json:"date_to,omitempty" jsonschema:"End date YYYY-MM-DD (pedidos only)"`
	UpdatedSince string `json:"updated_since,omitempty" jsonschema:"Updated since, format YYYY-MM-DD HH:MM:SS (São Paulo time)"`
	NewestFirst  bool   `json:"newest_first,omitempty" jsonschema:"Order newest first"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 25, default 10"`
	Offset       int    `json:"offset,omitempty" jsonschema:"Zero-based result offset, default 0"`
	Details      *bool  `json:"details,omitempty" jsonschema:"Fetch each match in full (default true)"`
}

type searchRecordsOutput struct {
	Account  string `json:"account"`
	Resource string `json:"resource"`
	Source   string `json:"source"`
	Total    int    `json:"total"`
	Offset   int    `json:"offset"`
	Items    []Item `json:"items"`
	Note     string `json:"note,omitempty"`
}

// searchRecordsDescription tells an agent when to use the live search.
const searchRecordsDescription = `Live query against Olist for a granted account; use for the latest/newest records, for lookups by name/tax id/email/order number/date, or when list_records says the mirror is incomplete. Costs Olist API reads, so keep limit small. Filters supported per resource: produtos: name, code (SKU), status, updated_since; contatos: name, code, tax_id (CPF/CNPJ), email, status, updated_since; pedidos: number, name (customer), code (customer code), tax_id, status, date_from, date_to, updated_since. Status values: produtos status is A (active), I (inactive), E (deleted); pedidos status is Olist's numeric situation: 0 Aberta, 1 Faturada, 2 Cancelada, 3 Aprovada, 4 Preparando Envio, 5 Enviada, 6 Entregue, 7 Pronto Envio, 8 Dados Incompletos, 9 Nao Entregue, 10 Em Devolucao. newest_first is supported for contatos and pedidos but NOT produtos (the gateway returns an error for produtos). date_from/date_to filter by order creation date. Dates are YYYY-MM-DD for date_from and date_to and "YYYY-MM-DD HH:MM:SS" (São Paulo time) for updated_since.`

// accountResources is the fixed mirrored set, always reported in this order.
var accountResources = []string{"produtos", "contatos", "pedidos"}

// addAccountTools registers the per-account read tools. Authorization for every
// tool is derived from the verified token, never from tool arguments.
func addAccountTools(s *mcp.Server, db ReadStore) error {
	return addAccountToolsWithGateway(s, db, nil)
}

// addAccountToolsWithGateway registers the per-account tools. A nil gateway
// keeps the mirror-only tools; a non-nil gateway adds live reads.
func addAccountToolsWithGateway(s *mcp.Server, db ReadStore, gw Gateway) error {
	if s == nil || db == nil {
		return errors.New("server and store required")
	}
	mcp.AddTool(s, &mcp.Tool{Name: "get_record", Description: "Fetch one record for a granted account. Reads the local mirror unless refresh is true or the mirror misses, in which case it reads Olist live."}, getRecordWithGateway(db, gw))
	mcp.AddTool(s, &mcp.Tool{Name: "sync_status", Description: "Report mirror sync status for every resource of a granted account."}, syncStatus(db))
	if gw != nil {
		mcp.AddTool(s, &mcp.Tool{Name: "search_records", Description: searchRecordsDescription}, searchRecords(gw))
	}
	return nil
}

// granted reports whether the verified token carries the requested account.
// The account argument must never widen access.
func granted(req *mcp.CallToolRequest, account string) bool {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return false
	}
	accounts, ok := req.Extra.TokenInfo.Extra["accounts"].([]string)
	return ok && slices.Contains(accounts, account)
}

// gatewayMessage maps a Gateway error to an agent-actionable message without
// leaking internals.
func gatewayMessage(err error) error {
	if errors.Is(err, ErrNotFound) {
		return errors.New("record not found")
	}
	if errors.Is(err, ErrNotConnected) {
		return errors.New(err.Error())
	}
	var limited *RateLimitedError
	if errors.As(err, &limited) {
		return errors.New(limited.Error())
	}
	return errors.New("could not read the record")
}

// decodePayload decodes a stored or fetched record payload without losing
// numeric precision.
func decodePayload(raw json.RawMessage) (any, error) {
	var payload any
	if !json.Valid(raw) {
		return nil, errors.New("invalid mirror record")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, errors.New("invalid mirror record")
	}
	return payload, nil
}

// formatObserved renders an observation timestamp for tool output.
func formatObserved(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func getRecord(db ReadStore) func(context.Context, *mcp.CallToolRequest, getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
	return getRecordWithGateway(db, nil)
}

func getRecordWithGateway(db ReadStore, gw Gateway) func(context.Context, *mcp.CallToolRequest, getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
		out := RecordOutput{}
		if !granted(req, in.Account) {
			return nil, out, errors.New("account access denied")
		}
		if !slices.Contains(accountResources, in.Resource) {
			return nil, out, errors.New("unsupported resource")
		}
		if in.ID == "" {
			return nil, out, errors.New("unsupported resource")
		}
		if gw != nil {
			res, err := gw.Record(ctx, in.Account, in.Resource, in.ID, in.Refresh)
			if err != nil {
				return nil, out, gatewayMessage(err)
			}
			payload, err := decodePayload(res.Payload)
			if err != nil {
				return nil, RecordOutput{}, err
			}
			out = RecordOutput{Account: in.Account, Resource: in.Resource, ID: res.ID, Payload: payload, ObservedAt: formatObserved(res.ObservedAt), Source: string(res.Source)}
			return nil, out, nil
		}
		rec, err := db.Get(ctx, in.Account, in.Resource, in.ID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, out, errors.New("record not found")
			}
			return nil, out, errors.New("mirror query failed")
		}
		payload, err := decodePayload(rec.Payload)
		if err != nil {
			return nil, RecordOutput{}, err
		}
		out = RecordOutput{Account: in.Account, Resource: in.Resource, ID: rec.RemoteID, Payload: payload, ObservedAt: formatObserved(rec.ObservedAt), Source: string(SourceMirror)}
		return nil, out, nil
	}
}

func searchRecords(gw Gateway) func(context.Context, *mcp.CallToolRequest, searchRecordsInput) (*mcp.CallToolResult, searchRecordsOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in searchRecordsInput) (*mcp.CallToolResult, searchRecordsOutput, error) {
		out := searchRecordsOutput{}
		if !granted(req, in.Account) {
			return nil, out, errors.New("account access denied")
		}
		if !slices.Contains(accountResources, in.Resource) {
			return nil, out, errors.New("unsupported resource")
		}
		limit := in.Limit
		if limit == 0 {
			limit = 10
		}
		if limit < 1 || limit > MaxSearchLimit {
			return nil, out, errors.New("invalid pagination")
		}
		if in.Offset < 0 {
			return nil, out, errors.New("invalid pagination")
		}
		if in.DateFrom != "" {
			if _, err := time.Parse("2006-01-02", in.DateFrom); err != nil {
				return nil, out, errors.New("invalid date_from: use YYYY-MM-DD")
			}
		}
		if in.DateTo != "" {
			if _, err := time.Parse("2006-01-02", in.DateTo); err != nil {
				return nil, out, errors.New("invalid date_to: use YYYY-MM-DD")
			}
		}
		if in.UpdatedSince != "" {
			if _, err := time.Parse("2006-01-02 15:04:05", in.UpdatedSince); err != nil {
				return nil, out, errors.New("invalid updated_since: use YYYY-MM-DD HH:MM:SS")
			}
		}
		details := true
		if in.Details != nil {
			details = *in.Details
		}
		q := SearchQuery{
			Resource: in.Resource,
			Filters: SearchFilters{
				Name: in.Name, Code: in.Code, TaxID: in.TaxID, Email: in.Email,
				Number: in.Number, Status: in.Status, DateFrom: in.DateFrom,
				DateTo: in.DateTo, UpdatedSince: in.UpdatedSince,
			},
			Limit: limit, Offset: in.Offset, NewestFirst: in.NewestFirst, Details: details,
		}
		res, err := gw.Search(ctx, in.Account, q)
		if err != nil {
			return nil, out, gatewayMessage(err)
		}
		items := make([]Item, 0, len(res.Items))
		for _, r := range res.Items {
			payload, err := decodePayload(r.Payload)
			if err != nil {
				return nil, searchRecordsOutput{}, err
			}
			items = append(items, Item{ID: r.ID, Payload: payload, ObservedAt: formatObserved(r.ObservedAt)})
		}
		// Why: a short page needs an explanation, e.g. the rate limit
		// stopped the search, so the agent does not mistake it for all there is.
		out = searchRecordsOutput{Account: in.Account, Resource: in.Resource, Source: string(SourceOlist), Total: res.Total, Offset: res.Offset, Items: items, Note: res.Note}
		return nil, out, nil
	}
}

func syncStatus(db ReadStore) func(context.Context, *mcp.CallToolRequest, syncStatusInput) (*mcp.CallToolResult, SyncStatusOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in syncStatusInput) (*mcp.CallToolResult, SyncStatusOutput, error) {
		out := SyncStatusOutput{}
		if !granted(req, in.Account) {
			return nil, out, errors.New("account access denied")
		}
		out.Account = in.Account
		out.Resources = make([]ResourceStatus, 0, len(accountResources))
		for _, resource := range accountResources {
			cov, err := db.GetCoverage(ctx, in.Account, resource)
			if err != nil {
				if errors.Is(err, store.ErrNoCoverage) {
					out.Resources = append(out.Resources, ResourceStatus{Resource: resource, Status: string(store.StatusPending)})
					continue
				}
				return nil, SyncStatusOutput{}, errors.New("coverage query failed")
			}
			last := ""
			if !cov.LastSuccessAt.IsZero() {
				last = cov.LastSuccessAt.UTC().Format(time.RFC3339Nano)
			}
			out.Resources = append(out.Resources, ResourceStatus{Resource: resource, Status: string(cov.Status), SyncClass: cov.SyncClass, LastSuccessAt: last, Cursor: cov.Cursor})
		}
		return nil, out, nil
	}
}
