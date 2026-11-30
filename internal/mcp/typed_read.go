package mcp

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const readTool = "read"

type TypedReader interface {
	ReadSchema(*policy.Credential) map[string]any
	ReadEntities(*policy.Credential) []string
	DescribeRead(*policy.Credential, string, ...string) *query.ReadDescription
	Read(context.Context, *policy.Credential, json.RawMessage, query.ReadActions) (query.ReadPage, error)
}

type RecordLoader interface {
	LoadReadRecord(context.Context, *policy.Credential, string, string, int64, int, *proxy.Report) (bool, *proxy.ReadFailure)
}

type TypedRead struct {
	Reader           TypedReader
	Loader           RecordLoader
	Demand           func(context.Context, string, replica.Resource) (time.Duration, error)
	DemandWindows    func(context.Context, string, replica.Resource, []replica.Window) (time.Duration, error)
	DemandCollection func(context.Context, string, replica.Resource, int64) (time.Duration, error)
}

func (t *tools) registerTypedRead(service *sdk.Server) {
	if t.typed.Reader == nil {
		return
	}
	spec := tool{name: readTool, description: "Read records or groups. Call describe with an entity to see its fields, filters, sort options and relations."}
	t.byName[spec.name] = spec
	service.AddTool(&sdk.Tool{
		Name: spec.name, Description: spec.description,
		InputSchema: map[string]any{"type": "object"},
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return t.runTypedRead(ctx, req.Params.Arguments), nil
	})
}

func (t *tools) runTypedRead(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
	cred, _ := proxy.CredentialFromContext(ctx)
	report := proxy.Report{Route: readTool}
	defer func() { server.Report(ctx, report) }()
	selected := make(map[string]string)
	var slugs []string
	page, err := t.typed.Reader.Read(ctx, cred, raw, query.ReadActions{
		Authorize: func(operation string, selections []policy.Selection) {
			report.OperationID = operation
			report.FixedFilters = make(map[string][]string)
			for _, selection := range selections {
				for name, values := range selection.FixedFilters {
					if len(selections) > 1 {
						name = selection.Account + "." + name
					}
					report.FixedFilters[name] = values
				}
			}
		},
		Plan: func(estimated int) { report.ReadEstimatedRows = estimated },
		Resolve: func(ctx context.Context, slug string) (string, error) {
			account, err := t.accounts.BySlug(ctx, slug)
			if err != nil {
				return "", err
			}
			if account.Status != accounts.StatusActive {
				return "", query.ReadError{Code: "authorization_required", Message: "Select an authorized account."}
			}
			selected[account.ID] = slug
			slugs = append(slugs, slug)
			return account.ID, nil
		},
		Load: func(ctx context.Context, account, operation string, id int64) (bool, error) {
			before := report.Attempts
			found, failure := t.typed.Loader.LoadReadRecord(ctx, cred, account, operation, id, query.MaxReadLoads, &report)
			if report.Attempts > before {
				if report.AccountAttempts == nil {
					report.AccountAttempts = make(map[string]int)
				}
				report.AccountAttempts[selected[account]] += report.Attempts - before
			}
			if failure != nil {
				code := "query_unavailable"
				message := "Try again or select a different record."
				switch failure.Code {
				case "query_limit":
					return false, query.ReadAttemptLimitError()
				case "rate_limited", "permission_denied":
					code = failure.Code
				case "upstream_timeout":
					code = "query_timeout"
				}
				return false, query.ReadError{Code: code, Message: message, RetryAfter: int(math.Ceil(failure.RetryAfter.Seconds()))}
			}
			return found, nil
		},
		Demand:           t.typed.Demand,
		DemandWindows:    t.typed.DemandWindows,
		DemandCollection: t.typed.DemandCollection,
	})
	report.Account = strings.Join(slugs, ",")
	if err != nil {
		report.Cause = err
		return typedReadError(&report, query.PublicReadError(err))
	}
	if report.ReadSource == "" {
		report.RecordRead(proxy.SourceReplica)
	}
	result, size, err := encodeResult(page, false)
	if err != nil || size > maxResultBytes {
		return typedReadError(&report, query.ReadError{Code: "response_too_large", Message: "Use fewer fields or a smaller limit."})
	}
	report.ReadReturnedRows = len(page.Rows)
	return result
}

func typedReadError(report *proxy.Report, problem query.ReadError) *sdk.CallToolResult {
	report.Code = problem.Code
	result, _, _ := encodeResult(map[string]query.ReadError{"error": problem}, true)
	return result
}
