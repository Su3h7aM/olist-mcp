package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

// ReplicaReader is the read-only replica surface used by the account tools.
// *replicaread.Reader satisfies it: Page serves list_records, Record serves
// get_record and Coverage serves sync_status and the list_records coverage
// block.
type ReplicaReader interface {
	Page(ctx context.Context, account, resource string, expand bool, limit, offset int) (replicaread.Page, error)
	Record(ctx context.Context, account, resource, remoteID string, expand bool) (replicaread.Row, bool, error)
	Coverage(ctx context.Context, account, resource string) (replicaread.Coverage, error)
}

// RecordOutput is the envelope for one record. Resource is the public name
// (produtos, contatos or pedidos).
type RecordOutput struct {
	Account          string `json:"account"`
	Resource         string `json:"resource"`
	ID               string `json:"id"`
	Payload          any    `json:"payload"`
	ObservedAt       string `json:"observed_at"`
	Source           string `json:"source"`
	ReplicaSaved     *bool  `json:"replica_saved,omitempty"`
	ReplicaSaveError string `json:"replica_save_error,omitempty"`
}

// ResourceStatus is the sync state of one resource within an account.
type ResourceStatus struct {
	Resource      string `json:"resource"`
	Status        string `json:"status"`
	LastSuccessAt string `json:"last_success_at,omitempty"`
}

// SyncStatusOutput lists every replicated resource for one account.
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
	Resource string `json:"resource" jsonschema:"Detail-bearing resource name"`
	ID       string `json:"id" jsonschema:"Remote record ID (required)"`
	Expand   bool   `json:"expand,omitempty" jsonschema:"Resolve foreign-key references to current related records; default false"`
}

type syncStatusInput struct {
	Account string `json:"account,omitempty" jsonschema:"Account ID granted to this client; omit it when the token grants exactly one account (see list_accounts)"`
}

// listAccountsInput takes no arguments.
type listAccountsInput struct{}

// getRecordDescription says what the tool reads and how to call it.
var getRecordDescription = `Read one record from SQLite for a granted account, falling back to Olist and saving on a miss. expand=false (default) returns the Olist response shape with foreign keys as IDs only. expand=true resolves foreign-key references into related records, fetching missing references from Olist and saving them first; references Olist cannot return remain IDs and are marked unresolved. Resolved data is the current replica value, not the snapshot when the parent was created. Callers cannot pick fields. Supported resources: ` + strings.Join(DetailResourceNames(), ", ") + `. id is required; account must be granted.`

// syncStatusDescription documents the status enum.
const syncStatusDescription = `Report replica sync status for every resource of a granted account. Reads the local replica only. status per resource is one of pending, running, paused, done, error; last_success_at is RFC3339 in America/Sao_Paulo time (offset -03:00). account may be omitted when the token grants exactly one account; call list_accounts for your account ids. Example: {"account": "loja-a"}.`

// listAccountsDescription documents the no-input read tool.
const listAccountsDescription = `List the accounts this token may read (id and display_name). Reads local configuration only, no inputs. When the token grants exactly one account, the other tools default to it and account may be omitted; otherwise account is required. Example: {}.`

// publicResourcesOrder is the fixed replicated set, always reported in this order.
var publicResourcesOrder = []string{ResourceProdutos, ResourceContatos, ResourcePedidos}

func getRecordInputSchema() (any, error) {
	return inputSchema[getRecordInput](func(s *jsonschema.Schema) {
		setEnum(s, "resource", DetailResourceNames()...)
	})
}

func syncStatusInputSchema() (any, error) {
	return inputSchema[syncStatusInput](nil)
}

func listAccountsInputSchema() (any, error) {
	return inputSchema[listAccountsInput](nil)
}

// addAccountTools registers the per-account read tools. Authorization for every
// tool is derived from the verified token, never from tool arguments.
func addAccountTools(s *mcp.Server, reader ReplicaReader) error {
	return addAccountToolsWithGateway(s, reader, nil)
}

// addAccountToolsWithGateway registers the per-account tools. A nil gateway
// keeps the replica-only tools; a non-nil gateway adds live reads.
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
	// get_record reads live only on a replica miss when a Gateway is configured,
	// so its open-world hint follows the Gateway.
	mcp.AddTool(s, &mcp.Tool{Name: "get_record", Description: getRecordDescription, Annotations: toolAnnotations(gw != nil), InputSchema: getSchema}, getRecordWithGateway(reader, gw))
	mcp.AddTool(s, &mcp.Tool{Name: "sync_status", Description: syncStatusDescription, Annotations: toolAnnotations(false), InputSchema: syncSchema}, syncStatus(reader))
	mcp.AddTool(s, &mcp.Tool{Name: "list_accounts", Description: listAccountsDescription, Annotations: toolAnnotations(false), InputSchema: accountsSchema}, listAccounts())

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
		return nil, errors.New("invalid replica record")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, errors.New("invalid replica record")
	}
	return payload, nil
}

// formatObservedString renders a replica RFC3339 timestamp in
// America/Sao_Paulo time. Values that do not parse pass through unchanged;
// an empty input stays empty.
func formatObservedString(raw string) string {
	if raw == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return timestamp.Format(parsed)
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
		endpoint, ok := DetailResources[in.Resource]
		if !ok {
			return nil, out, resourceError(in.Resource)
		}
		_ = endpoint
		row, found, err := reader.Record(ctx, account, in.Resource, in.ID, in.Expand)
		if err != nil {
			return nil, out, errors.New("replica query failed")
		}
		if !found {
			if gw == nil {
				return nil, out, errors.New("record not found")
			}
			res, err := gw.Record(ctx, account, in.Resource, in.ID)
			if err != nil {
				return nil, out, gatewayMessage(err)
			}
			payload, err := decodePayload(res.Payload)
			if err != nil {
				return nil, out, err
			}
			if res.Source == SourceReplica || (res.ReplicaSaved != nil && *res.ReplicaSaved) {
				row, found, err = reader.Record(ctx, account, in.Resource, in.ID, in.Expand)
				if err != nil {
					return nil, out, errors.New("replica query failed")
				}
				if found {
					payload = row.Fields
				}
			}
			out = RecordOutput{Account: account, Resource: in.Resource, ID: res.ID, Payload: payload, ObservedAt: timestamp.Format(res.ObservedAt), Source: string(res.Source), ReplicaSaved: res.ReplicaSaved, ReplicaSaveError: res.ReplicaSaveError}
			return nil, out, nil
		}
		out = RecordOutput{Account: account, Resource: in.Resource, ID: row.RemoteID, Payload: row.Fields, ObservedAt: formatObservedString(row.ObservedAt), Source: string(SourceReplica)}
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
