package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
)

// ReplicaReader is the read-only replica surface used by the account tools.
// *replicaread.Reader satisfies it: Page serves list_records, Record serves
// get_record and Coverage serves sync_status and the list_records coverage
// block.
type ReplicaReader interface {
	Page(ctx context.Context, account, resource, view string, limit, offset int) (replicaread.Page, error)
	Record(ctx context.Context, account, resource, remoteID, view string) (replicaread.Row, bool, error)
	Coverage(ctx context.Context, account, resource string) (replicaread.Coverage, error)
}

// RecordOutput is the envelope for one record. Resource is the public name
// (products, customers or orders).
type RecordOutput struct {
	Account    string `json:"account"`
	Resource   string `json:"resource"`
	ID         string `json:"id"`
	Payload    any    `json:"payload"`
	ObservedAt string `json:"observed_at"`
	Source     string `json:"source"`
}

// ResourceStatus is the sync state of one resource within an account.
// Progress is present only when the mirror reports it.
type ResourceStatus struct {
	Resource      string   `json:"resource"`
	Status        string   `json:"status"`
	LastSuccessAt string   `json:"last_success_at,omitempty"`
	Progress      *float64 `json:"progress,omitempty"`
}

// SyncStatusOutput lists every mirrored resource for one account.
type SyncStatusOutput struct {
	Account   string           `json:"account"`
	Resources []ResourceStatus `json:"resources"`
}

// AccountEntry is one granted account.
type AccountEntry struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// ListAccountsOutput lists the accounts the token may read.
type ListAccountsOutput struct {
	Accounts []AccountEntry `json:"accounts"`
}

type getRecordInput struct {
	Account  string `json:"account,omitempty" jsonschema:"Account ID granted to this client; omit it when the token grants exactly one account (see list_accounts)"`
	Resource string `json:"resource" jsonschema:"One of products, customers or orders"`
	ID       string `json:"id" jsonschema:"Remote record ID (required)"`
	Refresh  bool   `json:"refresh,omitempty" jsonschema:"When true, re-read the record live from Olist even if the mirror has it"`
}

type syncStatusInput struct {
	Account string `json:"account,omitempty" jsonschema:"Account ID granted to this client; omit it when the token grants exactly one account (see list_accounts)"`
}

// listAccountsInput takes no arguments.
type listAccountsInput struct{}

type searchRecordsInput struct {
	Account      string `json:"account,omitempty" jsonschema:"Account ID granted to this client; omit it when the token grants exactly one account (see list_accounts)"`
	Resource     string `json:"resource" jsonschema:"One of products, customers or orders"`
	View         string `json:"view,omitempty" jsonschema:"summary for the small field set (default) or full for the whole payload"`
	Name         string `json:"name,omitempty" jsonschema:"Name filter"`
	Code         string `json:"code,omitempty" jsonschema:"SKU or customer code filter"`
	TaxID        string `json:"tax_id,omitempty" jsonschema:"CPF/CNPJ filter"`
	Email        string `json:"email,omitempty" jsonschema:"Email filter"`
	Number       int    `json:"number,omitempty" jsonschema:"Order number filter (orders only)"`
	Status       string `json:"status,omitempty" jsonschema:"Status filter, validated against the resource domain"`
	DateFrom     string `json:"date_from,omitempty" jsonschema:"Start date YYYY-MM-DD in America/Sao_Paulo (orders only)"`
	DateTo       string `json:"date_to,omitempty" jsonschema:"End date YYYY-MM-DD in America/Sao_Paulo (orders only)"`
	UpdatedSince string `json:"updated_since,omitempty" jsonschema:"Updated since, format YYYY-MM-DD HH:MM:SS in America/Sao_Paulo"`
	NewestFirst  bool   `json:"newest_first,omitempty" jsonschema:"Order newest first"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 25, default 10"`
	Offset       int    `json:"offset,omitempty" jsonschema:"Zero-based result offset, default 0"`
	Details      *bool  `json:"details,omitempty" jsonschema:"Fetch each match in full (default true)"`
}

type searchRecordsOutput struct {
	Account    string `json:"account"`
	Resource   string `json:"resource"`
	Source     string `json:"source"`
	View       string `json:"view"`
	Total      int    `json:"total"`
	Offset     int    `json:"offset"`
	Limit      int    `json:"limit"`
	HasMore    bool   `json:"has_more"`
	NextOffset *int   `json:"next_offset,omitempty"`
	Items      []Item `json:"items"`
	Note       string `json:"note,omitempty"`
}

// getRecordDescription says what the tool reads, what refresh costs, and how
// to call it.
const getRecordDescription = `Fetch one record by id for a granted account. Reads the local mirror; with refresh true, or on a mirror miss when a live backend is configured, it reads Olist live, which spends API quota and may answer rate-limited (wait the reported delay before retrying). resource is one of products, customers, orders (stored by Olist as produtos, contatos, pedidos). id is required. Output timestamps are RFC3339 in America/Sao_Paulo time (offset -03:00). account may be omitted when the token grants exactly one account; call list_accounts for your account ids. Example: {"resource": "orders", "id": "123"}.`

// syncStatusDescription documents the status enum.
const syncStatusDescription = `Report mirror sync status for every resource of a granted account. Reads the local mirror only. status per resource is one of pending, partial, complete, error, not_applicable; last_success_at is RFC3339 in America/Sao_Paulo time (offset -03:00); progress is present only when the mirror reports it. account may be omitted when the token grants exactly one account; call list_accounts for your account ids. Example: {"account": "loja-a"}.`

// listAccountsDescription documents the no-input read tool.
const listAccountsDescription = `List the accounts this token may read (id and display_name). Reads local configuration only, no inputs. When the token grants exactly one account, the other tools default to it and account may be omitted; otherwise account is required. Example: {}.`

// searchRecordsDescription tells an agent when to use the live search.
const searchRecordsDescription = `Live query against Olist for a granted account; use for the latest/newest records, for lookups by name/tax id/email/order number/date, or when list_records says the mirror is incomplete. Reads Olist live, never the mirror: each call spends API quota, so keep limit small, and a call may answer rate-limited (wait the reported delay before retrying). resource is one of products, customers, orders (stored by Olist as produtos, contatos, pedidos). view is summary (default) or full. Summary fields: products: id, sku, descricao, gtin, situacao, unidade, price; customers: id, nome, cpfCnpj, email, telefone, situacao; orders: id, numeroPedido, data, situacao, cliente (id and nome), valorTotalPedido. Filters supported per resource: products: name, code (SKU), status, updated_since; customers: name, code, tax_id (CPF/CNPJ), email, status, updated_since; orders: number, name (customer), code (customer code), tax_id, status, date_from, date_to, updated_since. Status values: products status is A (active), I (inactive), E (deleted); customers status is situacao B (active), A (active with system access), I (inactive), E (deleted) or statusCrm L (lead), P (prospect), C (client), I (inactive); orders status is Olist's numeric situation: 0 Aberta, 1 Faturada, 2 Cancelada, 3 Aprovada, 4 Preparando Envio, 5 Enviada, 6 Entregue, 7 Pronto Envio, 8 Dados Incompletos, 9 Nao Entregue, 10 Em Devolucao. newest_first is supported for customers and orders but NOT produtos (the gateway returns an error for produtos). date_from/date_to filter by order creation date. Date inputs are YYYY-MM-DD days in America/Sao_Paulo and updated_since is YYYY-MM-DD HH:MM:SS in America/Sao_Paulo; output timestamps are RFC3339 in America/Sao_Paulo time (offset -03:00). account may be omitted when the token grants exactly one account; call list_accounts for your account ids. Example: {"resource": "orders", "status": "1", "limit": 10}.`

// publicResourcesOrder is the fixed mirrored set, always reported in this order.
var publicResourcesOrder = []string{ResourceProducts, ResourceCustomers, ResourceOrders}

func getRecordInputSchema() (any, error) {
	return inputSchema[getRecordInput](func(s *jsonschema.Schema) {
		setEnum(s, "resource", publicResources...)
	})
}

func syncStatusInputSchema() (any, error) {
	return inputSchema[syncStatusInput](nil)
}

func listAccountsInputSchema() (any, error) {
	return inputSchema[listAccountsInput](nil)
}

func searchRecordsInputSchema() (any, error) {
	return inputSchema[searchRecordsInput](func(s *jsonschema.Schema) {
		setEnum(s, "resource", publicResources...)
		setEnum(s, "view", ViewSummary, ViewFull)
		setEnum(s, "status", searchStatusValues...)
		setBounds(s, "limit", floatPtr(1), floatPtr(MaxSearchLimit))
		setBounds(s, "offset", floatPtr(0), nil)
	})
}

// addAccountTools registers the per-account read tools. Authorization for every
// tool is derived from the verified token, never from tool arguments.
func addAccountTools(s *mcp.Server, reader ReplicaReader) error {
	return addAccountToolsWithGateway(s, reader, nil)
}

// addAccountToolsWithGateway registers the per-account tools. A nil gateway
// keeps the mirror-only tools; a non-nil gateway adds live reads.
func addAccountToolsWithGateway(s *mcp.Server, reader ReplicaReader, gw Gateway) error {
	if s == nil || reader == nil {
		return errors.New("server and replica reader required")
	}
	getSchema, err := getRecordInputSchema()
	if err != nil {
		return err
	}
	syncSchema, err := syncStatusInputSchema()
	if err != nil {
		return err
	}
	accountsSchema, err := listAccountsInputSchema()
	if err != nil {
		return err
	}
	// get_record reads live only when a Gateway is configured (refresh or a
	// mirror miss), so its open-world hint follows the Gateway.
	mcp.AddTool(s, &mcp.Tool{Name: "get_record", Description: getRecordDescription, Annotations: toolAnnotations(gw != nil), InputSchema: getSchema}, getRecordWithGateway(reader, gw))
	mcp.AddTool(s, &mcp.Tool{Name: "sync_status", Description: syncStatusDescription, Annotations: toolAnnotations(false), InputSchema: syncSchema}, syncStatus(reader))
	mcp.AddTool(s, &mcp.Tool{Name: "list_accounts", Description: listAccountsDescription, Annotations: toolAnnotations(false), InputSchema: accountsSchema}, listAccounts())
	if gw != nil {
		searchSchema, err := searchRecordsInputSchema()
		if err != nil {
			return err
		}
		mcp.AddTool(s, &mcp.Tool{Name: "search_records", Description: searchRecordsDescription, Annotations: toolAnnotations(true), InputSchema: searchSchema}, searchRecords(gw))
	}
	return nil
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

// decodePayload decodes a fetched live record payload without losing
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

// formatObserved renders an observation timestamp as RFC3339 in America/Sao_Paulo time.
func formatObserved(t time.Time) string {
	return formatBrasilia(t)
}

// formatObservedString renders a replica RFC3339 timestamp in
// America/Sao_Paulo time. Values that do not parse pass through unchanged;
// an empty input stays empty.
func formatObservedString(raw string) string {
	if raw == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return formatBrasilia(parsed)
	}
	return raw
}

func getRecord(reader ReplicaReader) func(context.Context, *mcp.CallToolRequest, getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
	return getRecordWithGateway(reader, nil)
}

func getRecordWithGateway(reader ReplicaReader, gw Gateway) func(context.Context, *mcp.CallToolRequest, getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
		out := RecordOutput{}
		account, err := resolveAccount(req, in.Account)
		if err != nil {
			return nil, out, err
		}
		if in.ID == "" {
			return nil, out, errors.New("id is required")
		}
		stored, err := parseResource(in.Resource)
		if err != nil {
			return nil, out, err
		}
		if gw != nil {
			res, err := gw.Record(ctx, account, stored, in.ID, in.Refresh)
			if err != nil {
				return nil, out, gatewayMessage(err)
			}
			payload, err := decodePayload(res.Payload)
			if err != nil {
				return nil, RecordOutput{}, err
			}
			out = RecordOutput{Account: account, Resource: in.Resource, ID: res.ID, Payload: payload, ObservedAt: formatObserved(res.ObservedAt), Source: string(res.Source)}
			return nil, out, nil
		}
		row, found, err := reader.Record(ctx, account, in.Resource, in.ID, ViewFull)
		if err != nil {
			return nil, out, errors.New("mirror query failed")
		}
		if !found {
			return nil, out, errors.New("record not found")
		}
		out = RecordOutput{Account: account, Resource: in.Resource, ID: row.RemoteID, Payload: row.Fields, ObservedAt: formatObservedString(row.ObservedAt), Source: string(SourceMirror)}
		return nil, out, nil
	}
}

func searchRecords(gw Gateway) func(context.Context, *mcp.CallToolRequest, searchRecordsInput) (*mcp.CallToolResult, searchRecordsOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in searchRecordsInput) (*mcp.CallToolResult, searchRecordsOutput, error) {
		out := searchRecordsOutput{}
		account, err := resolveAccount(req, in.Account)
		if err != nil {
			return nil, out, err
		}
		stored, err := parseResource(in.Resource)
		if err != nil {
			return nil, out, err
		}
		view, err := parseView(in.View)
		if err != nil {
			return nil, out, err
		}
		if err := validateStatus(in.Resource, in.Status); err != nil {
			return nil, out, err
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
			Resource: stored,
			Filters: SearchFilters{
				Name: in.Name, Code: in.Code, TaxID: in.TaxID, Email: in.Email,
				Number: in.Number, Status: in.Status, DateFrom: in.DateFrom,
				DateTo: in.DateTo, UpdatedSince: in.UpdatedSince,
			},
			Limit: limit, Offset: in.Offset, NewestFirst: in.NewestFirst, Details: details,
		}
		res, err := gw.Search(ctx, account, q)
		if err != nil {
			return nil, out, gatewayMessage(err)
		}
		items := make([]Item, 0, len(res.Items))
		for _, r := range res.Items {
			payload, err := decodePayload(r.Payload)
			if err != nil {
				return nil, searchRecordsOutput{}, err
			}
			if view == ViewSummary {
				payload = summarizeView(stored, payload)
			}
			items = append(items, Item{ID: r.ID, Payload: payload, ObservedAt: formatObserved(r.ObservedAt)})
		}
		out = searchRecordsOutput{
			Account: account, Resource: in.Resource, Source: string(SourceOlist),
			View: view, Total: res.Total, Offset: res.Offset, Limit: limit,
			Items: items, Note: res.Note,
		}
		// Why: a short page needs an explanation, e.g. the rate limit
		// stopped the search, so the agent does not mistake it for all there is.
		if res.Total > 0 {
			out.HasMore = res.Offset+len(items) < res.Total
		} else {
			out.HasMore = len(items) == limit && len(items) > 0
		}
		if out.HasMore {
			next := res.Offset + len(items)
			out.NextOffset = &next
		}
		return nil, out, nil
	}
}

func syncStatus(reader ReplicaReader) func(context.Context, *mcp.CallToolRequest, syncStatusInput) (*mcp.CallToolResult, SyncStatusOutput, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in syncStatusInput) (*mcp.CallToolResult, SyncStatusOutput, error) {
		out := SyncStatusOutput{}
		account, err := resolveAccount(req, in.Account)
		if err != nil {
			return nil, out, err
		}
		out.Account = account
		out.Resources = make([]ResourceStatus, 0, len(publicResourcesOrder))
		for _, public := range publicResourcesOrder {
			if _, err := parseResource(public); err != nil {
				return nil, SyncStatusOutput{}, err
			}
			cov, err := reader.Coverage(ctx, account, public)
			if err != nil {
				return nil, SyncStatusOutput{}, errors.New("coverage query failed")
			}
			last := formatObservedString(cov.LastSuccessAt)
			out.Resources = append(out.Resources, ResourceStatus{Resource: public, Status: cov.Status, LastSuccessAt: last})
		}
		return nil, out, nil
	}
}

// listAccounts returns the accounts the token grants. The display name is
// the account id; the replica holds no account directory, so the grant is
// the whole list and no store is consulted.
func listAccounts() func(context.Context, *mcp.CallToolRequest, listAccountsInput) (*mcp.CallToolResult, ListAccountsOutput, error) {
	return func(_ context.Context, req *mcp.CallToolRequest, _ listAccountsInput) (*mcp.CallToolResult, ListAccountsOutput, error) {
		out := ListAccountsOutput{}
		grant, ok := grantAccounts(req)
		if !ok {
			return nil, out, errors.New("account access denied")
		}
		out.Accounts = make([]AccountEntry, 0, len(grant))
		for _, id := range grant {
			out.Accounts = append(out.Accounts, AccountEntry{ID: id, DisplayName: id})
		}
		return nil, out, nil
	}
}
