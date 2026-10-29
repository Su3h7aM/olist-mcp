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

// RecordOutput is the envelope for one mirrored record.
type RecordOutput struct {
	Account    string `json:"account"`
	Resource   string `json:"resource"`
	ID         string `json:"id"`
	Payload    any    `json:"payload"`
	ObservedAt string `json:"observed_at"`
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
}

type syncStatusInput struct {
	Account string `json:"account" jsonschema:"Account ID granted to this client"`
}

// accountResources is the fixed mirrored set, always reported in this order.
var accountResources = []string{"produtos", "contatos", "pedidos"}

// addAccountTools registers the per-account read tools. Authorization for every
// tool is derived from the verified token, never from tool arguments.
func addAccountTools(s *mcp.Server, db ReadStore) error {
	if s == nil || db == nil {
		return errors.New("server and store required")
	}
	mcp.AddTool(s, &mcp.Tool{Name: "get_record", Description: "Fetch one locally mirrored record for a granted account."}, getRecord(db))
	mcp.AddTool(s, &mcp.Tool{Name: "sync_status", Description: "Report mirror sync status for every resource of a granted account."}, syncStatus(db))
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

func getRecord(db ReadStore) func(context.Context, *mcp.CallToolRequest, getRecordInput) (*mcp.CallToolResult, RecordOutput, error) {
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
		rec, err := db.Get(ctx, in.Account, in.Resource, in.ID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, out, errors.New("record not found")
			}
			return nil, out, errors.New("mirror query failed")
		}
		var payload any
		if !json.Valid(rec.Payload) {
			return nil, RecordOutput{}, errors.New("invalid mirror record")
		}
		decoder := json.NewDecoder(bytes.NewReader(rec.Payload))
		decoder.UseNumber()
		if err := decoder.Decode(&payload); err != nil {
			return nil, RecordOutput{}, errors.New("invalid mirror record")
		}
		out = RecordOutput{Account: in.Account, Resource: in.Resource, ID: rec.RemoteID, Payload: payload, ObservedAt: rec.ObservedAt.UTC().Format(time.RFC3339Nano)}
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
