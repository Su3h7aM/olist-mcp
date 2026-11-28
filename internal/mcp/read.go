package mcp

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const (
	defaultPageSize = 10
	maxAccounts     = 10
	maxRows         = 100
	queryTimeout    = 5 * time.Second
)

var errReplicaFilter = errors.New("filter has no supported replica predicate")

func (t *tools) run(ctx context.Context, spec tool, args arguments) *mcp.CallToolResult {
	credential, _ := proxy.CredentialFromContext(ctx)
	report := proxy.Report{Route: spec.name, OperationID: spec.operation}
	defer func() { server.Report(ctx, report) }()
	fail := func(code, message string) *mcp.CallToolResult {
		report.Code = code
		return toolError(message)
	}
	if !args.valid || len(args.Accounts) > maxAccounts || len(args.AfterID) > maxAccounts ||
		args.PageSize < 0 || args.PageSize > query.AgentRowLimit || len(args.request.Name) > 256 || len(args.request.SKU) > 256 {
		return fail("invalid_arguments", "invalid arguments or tool limits exceeded")
	}
	selected, err := spec.selections(credential, args.Accounts, args.request.Filters)
	switch {
	case errors.Is(err, policy.UnknownAccount), errors.Is(err, policy.DeniedOperation):
		return fail("unknown_account", "account not found")
	case errors.Is(err, policy.FixedOverride):
		return fail("fixed_filter_override", "a fixed filter cannot be supplied by the caller")
	case errors.Is(err, errReplicaFilter):
		return fail("unsupported_replica_filter", errReplicaFilter.Error())
	case err != nil:
		return fail("invalid_arguments", "invalid arguments")
	}
	limit := args.PageSize
	if limit == 0 {
		limit = defaultPageSize
	}
	if len(selected) > maxAccounts || (!spec.summary && !spec.detail && len(selected)*limit > maxRows) {
		return fail("tool_limits", "select fewer accounts or use a smaller page size")
	}
	if !validPageKeys(args.AfterID, selected) {
		return fail("invalid_arguments", "invalid page position")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	result := toolResult{Accounts: make([]accountResult, 0, len(selected)), Complete: true}
	fixedFilters := make(map[string][]string)
	selectedSlugs := make([]string, 0, len(selected))
	for _, selection := range selected {
		selectedSlugs = append(selectedSlugs, selection.Account)
		for name, values := range selection.FixedFilters {
			if len(selected) > 1 {
				name = selection.Account + "." + name
			}
			fixedFilters[name] = values
		}
	}
	report.Account = strings.Join(selectedSlugs, ",")
	report.FixedFilters = fixedFilters
	accountIDs := make([]string, 0, len(selected))
	for _, slug := range selectedSlugs {
		account, err := t.accounts.BySlug(ctx, slug)
		switch {
		case errors.Is(err, proxy.ErrAccountNotFound):
			return fail("unknown_account", "account not found")
		case err != nil:
			report.Cause = err
			return fail("account_lookup_failed", "cannot read the selected account")
		case account.Status != accounts.StatusActive:
			return fail("account_inactive", "account is inactive")
		}
		accountIDs = append(accountIDs, account.ID)
	}
	for index, selection := range selected {
		request := args.request
		request.Resource, request.Summary = spec.resource, spec.summary
		request.Filters = selection.Parameters
		if !spec.detail && !spec.summary {
			request.Limit, request.AfterID = limit, args.AfterID[selection.Account]
		}
		page, err := t.reader.ReadAgent(ctx, accountIDs[index], request)
		if err != nil {
			report.Cause = err
			return fail("replica_read_failed", "cannot read the replica")
		}
		result.Complete = result.Complete && page.Complete
		result.Accounts = append(result.Accounts, accountResult{
			Account: selection.Account, Filters: appliedFilters(request), Coverage: page.Coverage,
			Rows: spec.present(page.Rows), Complete: page.Complete, NextID: page.NextID, Truncated: page.Truncated,
			PageSize: request.Limit, AfterID: request.AfterID,
		})
	}
	response := boundedResult(result)
	if response.IsError {
		report.Code = "response_too_large"
	}
	return response
}

func (spec tool) selections(credential *policy.Credential, requested []string, filters url.Values) ([]policy.Selection, error) {
	if requested == nil && credential != nil {
		requested = []string{}
		for slug := range credential.Accounts {
			if spec.allowed(credential, slug) {
				requested = append(requested, slug)
			}
		}
	}
	selected, err := policy.Authorize(credential, policy.Request{OperationID: spec.operation, Accounts: requested, Parameters: filters})
	if err != nil {
		return nil, err
	}
	for _, selection := range selected {
		if !spec.allowsOrderDetail(credential, selection.Account) {
			return nil, policy.UnknownAccount
		}
		if !validFilters(spec.resource, selection.Parameters) {
			return nil, errReplicaFilter
		}
	}
	return selected, nil
}

func validPageKeys(positions map[string]int64, selected []policy.Selection) bool {
	for slug, position := range positions {
		if position < 1 {
			return false
		}
		found := false
		for _, selection := range selected {
			if slug == selection.Account {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func appliedFilters(request query.AgentRequest) map[string][]string {
	filters := make(map[string][]string, len(request.Filters))
	for name, values := range request.Filters {
		if name == "situacao" || name == "origemPedido" {
			filters[name] = []string{resourceLabel(request.Resource, name, values[0])}
		} else {
			filters[name] = values
		}
	}
	for name, value := range map[string]int64{"id": request.ID, "customer_id": request.CustomerID, "product_id": request.ProductID} {
		if value > 0 {
			filters[name] = []string{strconv.FormatInt(value, 10)}
		}
	}
	if request.Name != "" {
		filters["name_contains"] = []string{request.Name}
	}
	if request.SKU != "" {
		filters["sku"] = []string{request.SKU}
	}
	return filters
}
