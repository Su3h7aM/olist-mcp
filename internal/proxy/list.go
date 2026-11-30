package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type page struct {
	Limit  int64 `json:"limit"`
	Offset int64 `json:"offset"`
	Total  int64 `json:"total"`
}

type accountPage struct {
	request    page
	skip       int64
	fixedStart int64
	fixedLimit bool
}

type listResponse struct {
	items    []json.RawMessage
	envelope map[string]json.RawMessage
}

func decodeList(body []byte, slug string) (listResponse, *failure) {
	var result listResponse
	var records []map[string]json.RawMessage
	items := body
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		if err := json.Unmarshal(body, &result.envelope); err != nil {
			return listResponse{}, errBadResponse.because(nil)
		}
		items = result.envelope["itens"]
	}
	if err := json.Unmarshal(items, &records); err != nil || records == nil {
		return listResponse{}, errBadResponse.because(nil)
	}
	result.items = make([]json.RawMessage, 0, len(records))
	account, _ := json.Marshal(slug)
	for _, record := range records {
		item, failure := tagRecord(record, account)
		if failure != nil {
			return listResponse{}, failure
		}
		result.items = append(result.items, item)
	}
	return result, nil
}

func (list listResponse) body() ([]byte, *failure) {
	encoded, err := json.Marshal(list.items)
	if err == nil && list.envelope != nil {
		list.envelope["itens"] = encoded
		encoded, err = json.Marshal(list.envelope)
	}
	if err != nil {
		return nil, errBadResponse.because(nil)
	}
	return encoded, nil
}

func tagList(res *olist.Response, slug string) (*olist.Response, *failure) {
	list, failure := decodeList(res.Body, slug)
	if failure != nil || len(list.items) == 0 {
		return res, failure
	}
	res.Body, failure = list.body()
	return res, failure
}

func decodeCategoryList(body []byte, slug string) (listResponse, *failure) {
	page, err := replica.DecodeCategoryTree(body, 0, 0)
	if err != nil {
		return listResponse{}, errBadResponse.because(err)
	}
	result := listResponse{items: make([]json.RawMessage, 0, len(page.Items))}
	for _, root := range page.Items {
		tagged, failure := tagDetail(&olist.Response{Body: root}, slug)
		if failure != nil {
			return listResponse{}, failure
		}
		result.items = append(result.items, tagged.Body)
	}
	return result, nil
}

func tagCategoryTree(res *olist.Response, slug string) (*olist.Response, *failure) {
	list, failure := decodeCategoryList(res.Body, slug)
	if failure != nil {
		return nil, failure
	}
	if bytes.HasPrefix(bytes.TrimSpace(res.Body), []byte("{")) {
		res.Body = list.items[0]
	} else {
		res.Body, failure = list.body()
	}
	return res, failure
}

func tagDetail(res *olist.Response, slug string) (*olist.Response, *failure) {
	var record map[string]json.RawMessage
	if err := json.Unmarshal(res.Body, &record); err != nil {
		return nil, errBadResponse.because(err)
	}
	account, _ := json.Marshal(slug)
	body, failure := tagRecord(record, account)
	res.Body = body
	return res, failure
}

func tagRecord(record map[string]json.RawMessage, account json.RawMessage) (json.RawMessage, *failure) {
	if record == nil {
		return nil, errBadResponse.because(nil)
	}
	record["conta"] = account
	body, err := json.Marshal(record)
	if err != nil {
		return nil, errBadResponse.because(err)
	}
	return body, nil
}

func (h *Handler) merge(ctx context.Context, cred *policy.Credential, target target, accountIDs []string, selections []policy.Selection, report *Report) (*olist.Response, *failure) {
	_, paged := target.op.QueryParameter("limit")
	merged := listResponse{items: []json.RawMessage{}}
	combined := page{Limit: number(target.parameters, "limit", 100), Offset: number(target.parameters, "offset", 0)}
	invalidPage := paged && (combined.Limit < 1 || combined.Limit > 100 || combined.Offset < 0)
	report.AccountAttempts = make(map[string]int, len(selections))

	for index, selection := range selections {
		query := url.Values(selection.Parameters)
		if len(selection.FixedFilters) != 0 {
			if report.FixedFilters == nil {
				report.FixedFilters = make(map[string][]string)
			}
			for name, values := range selection.FixedFilters {
				report.FixedFilters[selection.Account+"."+name] = values
			}
		}
		var local accountPage
		if paged && !invalidPage {
			local = combined.forAccount(len(merged.items), url.Values(selection.FixedFilters))
			query.Set("limit", strconv.FormatInt(local.request.Limit, 10))
			query.Set("offset", strconv.FormatInt(local.request.Offset, 10))
		}
		previousAttempts := report.Attempts
		res, failure := h.readAccount(ctx, cred, accountIDs[index], target, query, report)
		if report.Attempts > previousAttempts {
			report.AccountAttempts[selection.Account] = report.Attempts - previousAttempts
		}
		if failure != nil || res.Status >= http.StatusBadRequest {
			return res, failure
		}
		if res.Status != http.StatusOK {
			return nil, errBadResponse.because(nil)
		}
		if invalidPage {
			return nil, errQuery.because(nil)
		}
		decode := decodeList
		if target.op.ID == replica.ListCategoryTree {
			decode = decodeCategoryList
		}
		list, failure := decode(res.Body, selection.Account)
		if failure != nil {
			return nil, failure
		}
		if index == 0 {
			merged.envelope = list.envelope
		} else if (merged.envelope == nil) != (list.envelope == nil) {
			return nil, errBadResponse.because(nil)
		}
		if !paged {
			if list.envelope["paginacao"] != nil {
				return nil, errBadResponse.because(nil)
			}
			merged.items = append(merged.items, list.items...)
			continue
		}

		items, contribution, failure := local.contribution(list)
		if failure != nil || contribution > math.MaxInt64-combined.Total {
			return nil, errBadResponse.because(nil)
		}
		combined.Total += contribution
		needed := min(combined.Limit-int64(len(merged.items)), max(contribution-local.skip, 0))
		if int64(len(items)) < needed {
			return nil, errBadResponse.because(nil)
		}
		merged.items = append(merged.items, items[:needed]...)
	}
	if paged {
		merged.envelope["paginacao"], _ = json.Marshal(combined)
	}
	body, failure := merged.body()
	if failure != nil {
		return nil, failure
	}
	return &olist.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
}

func number(query url.Values, name string, fallback int64) int64 {
	if !query.Has(name) {
		return fallback
	}
	value, _ := strconv.ParseInt(query.Get(name), 10, 64)
	return value
}

func (combined page) forAccount(collected int, fixed url.Values) accountPage {
	remaining := combined.Limit - int64(collected)
	skip := max(combined.Offset-combined.Total, 0)
	local := accountPage{request: page{Limit: max(remaining, 1), Offset: skip}, skip: skip}
	if fixed.Has("limit") {
		local.fixedLimit = true
		local.request.Limit = number(fixed, "limit", 0)
		local.request.Offset = 0
	}
	if fixed.Has("offset") {
		local.fixedStart = number(fixed, "offset", 0)
		local.request.Offset = local.fixedStart
	}
	return local
}

func (local accountPage) contribution(list listResponse) ([]json.RawMessage, int64, *failure) {
	request := local.request
	var metadata struct {
		Limit, Offset, Total *int64
	}
	if err := json.Unmarshal(list.envelope["paginacao"], &metadata); err != nil ||
		metadata.Limit == nil || metadata.Offset == nil || metadata.Total == nil ||
		*metadata.Limit != request.Limit || *metadata.Offset != request.Offset || *metadata.Total < 0 ||
		request.Offset < 0 || request.Limit < 1 ||
		int64(len(list.items)) != min(request.Limit, max(*metadata.Total-request.Offset, 0)) {
		return nil, 0, errBadResponse.because(nil)
	}
	total := max(*metadata.Total-local.fixedStart, 0)
	if local.fixedLimit {
		total = min(total, request.Limit)
	}
	discard := min(max(local.skip-(request.Offset-local.fixedStart), 0), int64(len(list.items)))
	return list.items[discard:], total, nil
}
