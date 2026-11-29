package mcp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestERPReadKeepsIDOrderAcrossPages(t *testing.T) {
	calls := 0
	fetch := func(operation string, id int64, params url.Values) (*olist.Response, *readError) {
		calls++
		if operation != replica.ListOrders || id != 0 || params.Get("situacao") != "3" || params.Get("limit") != "100" {
			t.Fatalf("unexpected call %s %d with %v", operation, id, params)
		}
		offset, _ := strconv.Atoi(params.Get("offset"))
		if offset != 0 && offset != 100 {
			t.Fatalf("unexpected offset %d", offset)
		}
		items := []json.RawMessage{}
		for index := offset; index < min(offset+100, 101); index++ {
			items = append(items, json.RawMessage(fmt.Sprintf(`{"id":%d,"valor":"0.03"}`, 101-index)))
		}
		body, _ := json.Marshal(map[string]any{"itens": items, "paginacao": map[string]int{"limit": 100, "offset": offset, "total": 101}})
		return &olist.Response{Body: body}, nil
	}
	request := query.AgentRequest{Resource: query.AgentOrders, Limit: 2, Filters: url.Values{"situacao": {"3"}}}
	page, problem := readERPList(t.Context(), fetch, replica.ListOrders, request)
	if problem != nil || calls != 2 || len(page.Rows) != 2 || page.NextID != 2 || replica.ReferenceID(page.Rows[0]) != 1 {
		t.Fatalf("page = %+v, calls = %d, error = %+v", page, calls, problem)
	}
	request.Limit, request.Summary = 0, true
	summary, problem := readERPList(t.Context(), fetch, replica.ListOrders, request)
	if problem != nil || len(summary.Rows) != 1 || string(summary.Rows[0]) != `{"count":101,"orders_with_value":101,"total_value":3.03}` {
		t.Fatalf("summary = %s, error = %+v", summary.Rows, problem)
	}
}
