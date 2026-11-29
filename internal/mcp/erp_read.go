package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func (t *tools) readPage(ctx context.Context, credential *policy.Credential, account accounts.Account, spec tool, request query.AgentRequest, report *proxy.Report) (query.AgentPage, *readError) {
	empty := query.AgentPage{Rows: []json.RawMessage{}}
	if account.Status != accounts.StatusActive {
		return empty, &readError{Code: "authorization_required", Message: "Ask an account administrator to authorize this ERP account."}
	}
	page, err := t.reader.ReadAgent(ctx, account.ID, request)
	if err == nil && page.Ready {
		report.RecordRead(proxy.SourceReplica)
		return page, nil
	}
	if err != nil {
		report.Cause = err
	}
	if t.erp == nil {
		return empty, readFailure("upstream_unavailable", 0)
	}
	fetch := func(operation string, id int64, params url.Values) (*olist.Response, *readError) {
		res, failure := t.erp.ReadAuthorized(ctx, credential, account.ID, operation, id, params, report)
		if failure != nil {
			return nil, readFailure(failure.Code, failure.RetryAfter)
		}
		switch res.Status {
		case http.StatusOK:
			return res, nil
		case http.StatusNotFound:
			if id != 0 {
				return nil, &readError{Code: "not_found", Message: "Check the record ID and ERP account."}
			}
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			return nil, &readError{Code: "invalid_filters", Message: "Check the filter values or narrow the search and try again."}
		}
		return nil, invalidERPResponse()
	}
	if request.ID == 0 {
		return readERPList(ctx, fetch, spec.operation, request)
	}
	res, problem := fetch(spec.operation, request.ID, request.Filters)
	if problem != nil {
		return empty, problem
	}
	if replica.ReferenceID(res.Body) != request.ID {
		return empty, invalidERPResponse()
	}
	if !query.AgentRowFits(request, res.Body) {
		empty.Truncated = true
		return empty, nil
	}
	row, err := query.ProjectAgentRow(request, res.Body)
	if err != nil {
		return empty, invalidERPResponse()
	}
	return query.AgentPage{Rows: []json.RawMessage{row}}, nil
}

type fetchERP func(operation string, id int64, params url.Values) (*olist.Response, *readError)

type erpRow struct {
	id   int64
	body json.RawMessage
}

func readERPList(ctx context.Context, fetch fetchERP, operation string, request query.AgentRequest) (query.AgentPage, *readError) {
	result := query.AgentPage{Rows: []json.RawMessage{}}
	params := url.Values{}
	for name, values := range request.Filters {
		params[name] = values
	}
	if request.Name != "" {
		params.Set("nome", request.Name)
	}
	if request.SKU != "" {
		params.Set("codigo", request.SKU)
	}
	limit, offset := int64(replicasync.PageSize), int64(0)
	if params.Has("offset") {
		offset, _ = strconv.ParseInt(params.Get("offset"), 10, 64)
	}
	fixedLimit := params.Has("limit")
	countOnly := request.Summary && request.Resource != query.AgentOrders && request.SKU == ""
	if fixedLimit {
		limit, _ = strconv.ParseInt(params.Get("limit"), 10, 64)
	} else if countOnly {
		limit = 1
	}
	var best []erpRow
	var summary erpSummary
	var expectedTotal int64 = -1
	seen := make(map[int64]struct{})
	for {
		if ctx.Err() != nil {
			return result, readFailure("upstream_timeout", 0)
		}
		params.Set("limit", strconv.FormatInt(limit, 10))
		params.Set("offset", strconv.FormatInt(offset, 10))
		res, problem := fetch(operation, 0, params)
		if problem != nil {
			return result, problem
		}
		page, err := replica.DecodeListPage(res.Body, limit, offset)
		if err != nil || limit < 1 || offset < 0 || expectedTotal >= 0 && page.Page.Total != expectedTotal {
			return result, invalidERPResponse()
		}
		expectedTotal = page.Page.Total
		if countOnly {
			summary.count = max(expectedTotal-offset, 0)
			if fixedLimit {
				summary.count = min(summary.count, limit)
			}
			break
		}
		for _, body := range page.Items {
			id := replica.ReferenceID(body)
			if _, duplicate := seen[id]; id <= 0 || duplicate {
				return result, invalidERPResponse()
			}
			seen[id] = struct{}{}
			if id <= request.AfterID {
				continue
			}
			var fields struct {
				Cliente struct{ ID int64 }
				SKU     string
				Valor   json.RawMessage
			}
			if err := json.Unmarshal(body, &fields); err != nil {
				return result, invalidERPResponse()
			}
			if request.CustomerID != 0 && fields.Cliente.ID != request.CustomerID || request.SKU != "" && fields.SKU != request.SKU {
				continue
			}
			if request.ProductID != 0 {
				matches, problem := hasProduct(fetch, id, request.ProductID)
				if problem != nil {
					return result, problem
				}
				if !matches {
					continue
				}
			}
			if request.Summary {
				value, err := query.AgentOrderValue(fields.Valor)
				if err != nil || !summary.add(value) {
					return result, invalidERPResponse()
				}
				continue
			}
			if len(best) == request.Limit+1 && id > best[len(best)-1].id {
				continue
			}
			best = append(best, erpRow{id, body})
			slices.SortFunc(best, func(left, right erpRow) int { return cmp.Compare(left.id, right.id) })
			best = best[:min(len(best), request.Limit+1)]
		}
		offset += int64(len(page.Items))
		if fixedLimit || offset >= expectedTotal {
			break
		}
	}
	if request.Summary {
		result.Rows = append(result.Rows, summary.row(request.Resource))
		return result, nil
	}
	if len(best) > request.Limit {
		best = best[:request.Limit]
		result.NextID = best[len(best)-1].id
	}
	for _, record := range best {
		row, err := query.ProjectAgentRow(request, record.body)
		if err != nil {
			return query.AgentPage{Rows: []json.RawMessage{}}, invalidERPResponse()
		}
		if !query.AgentRowFits(request, row) {
			result.Truncated = true
			continue
		}
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

func hasProduct(fetch fetchERP, order, product int64) (bool, *readError) {
	res, problem := fetch(replica.GetOrder, order, nil)
	if problem != nil {
		if problem.Code == "not_found" {
			return false, nil
		}
		return false, problem
	}
	if replica.ReferenceID(res.Body) != order {
		return false, invalidERPResponse()
	}
	dependencies, err := replica.OrderDependencies(res.Body)
	if err != nil {
		return false, invalidERPResponse()
	}
	return slices.Contains(dependencies, replica.Dependency{Resource: replica.Products.Name, ID: product}), nil
}

type erpSummary struct {
	count, valued int64
	scale         int32
	total         big.Rat
}

func (s *erpSummary) add(number *json.Number) bool {
	s.count++
	if number == nil {
		return true
	}
	var value pgtype.Numeric
	if err := value.Scan(number.String()); err != nil || value.Exp < -100 || value.Exp > 100 {
		return false
	}
	exponent := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(max(value.Exp, -value.Exp))), nil)
	var term big.Rat
	if value.Exp < 0 {
		term.SetFrac(value.Int, exponent)
	} else {
		term.SetInt(new(big.Int).Mul(value.Int, exponent))
	}
	s.total.Add(&s.total, &term)
	s.scale = max(s.scale, -value.Exp)
	s.valued++
	return true
}

func (s *erpSummary) row(resource query.AgentResource) json.RawMessage {
	if resource != query.AgentOrders {
		return json.RawMessage(fmt.Sprintf(`{"count":%d}`, s.count))
	}
	total := "null"
	if s.valued > 0 {
		total = s.total.FloatString(int(s.scale))
	}
	return json.RawMessage(fmt.Sprintf(`{"count":%d,"orders_with_value":%d,"total_value":%s}`, s.count, s.valued, total))
}

func invalidERPResponse() *readError {
	return &readError{Code: "invalid_erp_response", Message: "The ERP did not return a usable result. Try again."}
}

func readFailure(code string, delay time.Duration) *readError {
	switch code {
	case "rate_limited":
		seconds := int64(math.Ceil(delay.Seconds()))
		message := "The ERP request limit was reached. Try again shortly."
		if seconds > 0 {
			message = fmt.Sprintf("The ERP request limit was reached. Try again after %d seconds.", seconds)
		}
		return &readError{Code: code, Message: message, RetryAfter: seconds}
	case "account_not_authorized", "credential_rejected", "token_unavailable":
		return &readError{Code: "authorization_required", Message: "Ask an account administrator to authorize this ERP account."}
	case "permission_denied":
		return &readError{Code: code, Message: "Ask an account administrator to check the ERP permissions for this operation."}
	case "upstream_timeout", "request_canceled":
		return &readError{Code: "erp_timeout", Message: "The ERP request timed out. Try again or use narrower filters."}
	case "response_too_large":
		return &readError{Code: code, Message: "The result is too large. Try narrower filters."}
	case "upstream_invalid_response":
		return invalidERPResponse()
	default:
		return &readError{Code: "erp_unavailable", Message: "The ERP is unavailable. Try again shortly."}
	}
}
