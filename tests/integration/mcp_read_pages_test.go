//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func TestMCPDatePages(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders
 SET created_at=CASE WHEN account_id=$1 THEN DATE '2026-11-01' WHEN olist_id=42 THEN DATE '2026-11-02' END`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	const base = `{"entity":"orders","accounts":["empresa_01","empresa_02"],"fields":["order_number"],"limit":1,"order_by":[{"field":"created_at","direction":%q}]`
	for _, tc := range []struct {
		direction string
		want      []int
	}{
		{"asc", []int{100, 101, 200, 201}},
		{"desc", []int{200, 100, 101, 201}},
	} {
		args := fmt.Sprintf(base, tc.direction)
		var got []int
		cursor := ""
		for i := range len(tc.want) {
			request := args + `}`
			if cursor != "" {
				request = fmt.Sprintf(`%s,"cursor":%q}`, args, cursor)
			}
			page := readMCP(t, g, e.serviceToken, request)
			if page.Error != nil || len(page.Rows) != 1 || page.HasMore != (i < len(tc.want)-1) || page.HasMore != (page.Cursor != "") {
				t.Fatalf("%s page %d = %+v", tc.direction, i, page)
			}
			var row struct {
				OrderNumber int `json:"order_number"`
			}
			if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
				t.Fatal(err)
			}
			got = append(got, row.OrderNumber)
			cursor = page.Cursor
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s pages = %v, want %v", tc.direction, got, tc.want)
		}
	}
	args := fmt.Sprintf(base, "asc")
	page := readMCP(t, g, e.serviceToken, args+`,"offset":1}`)
	if page.Error != nil || page.Cursor == "" {
		t.Fatalf("offset page = %+v", page)
	}
	if next := readMCP(t, g, e.serviceToken, fmt.Sprintf(`%s,"cursor":%q}`, args, page.Cursor)); next.Error != nil || len(next.Rows) != 1 {
		t.Fatalf("resume after offset = %+v", next)
	}
	for _, request := range []string{
		fmt.Sprintf(`%s,"offset":0,"cursor":%q}`, args, page.Cursor),
		`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"id":42,"order_by":[{"field":"created_at","direction":"asc"}]}`,
	} {
		if refused := readMCP(t, g, e.serviceToken, request); refused.Error == nil || refused.Error.Code != "invalid_arguments" {
			t.Fatalf("invalid sort request accepted: %+v", refused)
		}
	}
	if refused := readMCP(t, g, e.serviceToken, fmt.Sprintf(`%s,"cursor":%q}`, fmt.Sprintf(base, "desc"), page.Cursor)); refused.Error == nil || refused.Error.Code != "invalid_cursor" {
		t.Fatalf("cursor accepted with changed sort: %+v", refused)
	}
}
