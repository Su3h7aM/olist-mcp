//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

type mcpToolSchema struct {
	Name, Description string
	InputSchema       *jsonschema.Schema
	Annotations       struct{ ReadOnlyHint bool }
}

func listMCPSchemas(t *testing.T, g *instance, token string) map[string]mcpToolSchema {
	t.Helper()
	res := sendMCP(t, g, token, "tools/list", "", `{}`)
	var envelope struct {
		Result struct{ Tools []mcpToolSchema }
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || envelope.Result.Tools == nil {
		t.Fatalf("invalid tools/list response (HTTP %d)", res.status)
	}
	byName := make(map[string]mcpToolSchema, len(envelope.Result.Tools))
	for _, tool := range envelope.Result.Tools {
		byName[tool.Name] = tool
	}
	return byName
}

type mcpDescription struct {
	InputSchema *jsonschema.Schema             `json:"input_schema"`
	Relations   map[string]query.ReadRelation  `json:"relations"`
	Dimensions  map[string]query.ReadDimension `json:"dimensions"`
	Size        int                            `json:"-"`
}

func describeMCPSchema(t *testing.T, g *instance, token, kind, name string) *jsonschema.Schema {
	t.Helper()
	return describeMCPArguments(t, g, token, fmt.Sprintf(`{%q:%q}`, kind, name)).InputSchema
}

func describeMCPArguments(t *testing.T, g *instance, token, args string) mcpDescription {
	t.Helper()
	res := sendMCP(t, g, token, "tools/call", "describe", args)
	var envelope struct {
		Result struct {
			IsError bool
			Data    json.RawMessage `json:"structuredContent"`
		}
	}
	var description mcpDescription
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || envelope.Result.IsError ||
		json.Unmarshal(envelope.Result.Data, &description) != nil || description.InputSchema == nil {
		t.Fatalf("describe %s failed (HTTP %d, %d bytes)", args, res.status, len(res.body))
	}
	description.Size = len(envelope.Result.Data)
	// D0086 adds synthetic <relation>_id fields; issue 0143 replaces this with the measured wire bound and paging.
	const maxReadDescriptionBytes = 12 << 10
	if description.Relations != nil && description.Size > maxReadDescriptionBytes {
		t.Errorf("describe %s uses %d bytes, want at most %d", args, description.Size, maxReadDescriptionBytes)
	}
	return description
}

func TestMCPCompactDiscovery(t *testing.T) {
	contract, err := olistfake.LoadContract(testsupport.ContractPath(t))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	seedMCP(t, e, account, 100, "North")
	actor := admin.Actor{}
	grantee, err := e.creds.Create(t.Context(), actor, "Discovery test")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, grantee.Token)
	var grants []storage.ModuleGrant
	seen := make(map[catalog.Scope]bool)
	for _, op := range catalog.Operations() {
		scope := op.Scope()
		if scope.Supported() && !seen[scope] {
			grants = append(grants, storage.ModuleGrant{Scope: scope})
			seen[scope] = true
		}
	}
	if err := e.creds.SetPermissions(t.Context(), actor, grantee.Credential.ID, []string{account, companies[1]}, grants); err != nil {
		t.Fatal(err)
	}
	access, refresh := rand.Text(), rand.Text()
	e.tokens = append(e.tokens, access, refresh)
	now := time.Now()
	expiry := now.Add(24 * time.Hour)
	if err := e.store.SaveTokens(t.Context(), e.ids[account], []byte("00000000000000"), storage.Tokens{
		Access: access, Refresh: refresh, AccessExpiry: now.Add(4 * time.Hour), RefreshExpiry: &expiry, ObtainedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	seed, err := contract.SeedReplica(t.Context(), e.pool, e.ids[account], access, refresh)
	if err != nil {
		t.Fatal(err)
	}
	fake, err := olistfake.NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(fake)
	defer upstream.Close()
	e.config.APIURL = upstream.URL + olistfake.APIPath
	e.config.TokenURL = upstream.URL + olistfake.TokenPath
	g := e.start()
	defer g.stop()
	token := grantee.Token
	if size := len(sendMCP(t, g, token, "tools/list", "", `{}`).body); size >= 50_000 {
		t.Fatalf("full tools/list uses %d bytes, want fewer than 50,000", size)
	} else {
		t.Logf("full tools/list uses %d bytes", size)
	}
	listing := listMCPSchemas(t, g, token)
	if !listing["describe"].Annotations.ReadOnlyHint {
		t.Fatal("describe is not read-only")
	}
	restricted := e.writer([]string{account, companies[1]},
		writeGrant(http.MethodPost, "/pedidos", account),
		filteredGrant(companies[1], replica.ListOrders, nil),
	)
	for _, args := range [][2]string{
		{`{"tool":"create_brand"}`, `{"tool":"unknown_tool"}`},
		{`{"entity":"brands"}`, `{"entity":"unknown_entity"}`},
		{`{"entity":"orders","relation":["items","product"]}`, `{"entity":"orders","relation":["items","unknown"]}`},
	} {
		denied := sendMCP(t, g, restricted, "tools/call", "describe", args[0])
		unknown := sendMCP(t, g, restricted, "tools/call", "describe", args[1])
		if !parseMCP(t, denied).IsError || denied.body != unknown.body {
			t.Fatal("describe distinguishes ungranted and unknown names")
		}
	}
	restrictedOrder := describeMCPSchema(t, g, restricted, "tool", "create_order")
	if !slices.Equal(restrictedOrder.Properties["account"].Enum, []any{account}) {
		t.Fatal("describe exposed accounts without write permission")
	}
	for _, op := range catalog.Operations() {
		if !op.MirrorWrite() {
			continue
		}
		name, _ := vocabulary.English(vocabulary.Operation, "", op.ID)
		t.Run(name, func(t *testing.T) {
			tool := listing[name]
			if tool.InputSchema == nil || tool.Description == "" || tool.Annotations.ReadOnlyHint || len(tool.InputSchema.Defs) != 0 {
				t.Fatal("missing or non-compact write entry")
			}
			full := describeMCPSchema(t, g, token, "tool", name)
			if !slices.Equal(tool.InputSchema.Required, full.Required) || (full.Properties["body"] != nil) != (op.WriteMedia != "") {
				t.Fatal("incorrect write argument discovery")
			}
			resolved, err := full.Resolve(nil)
			if err != nil || resolved.Validate(map[string]any{}) == nil {
				t.Fatalf("full write schema does not reject missing arguments: %v", err)
			}
			refused := parseMCP(t, sendMCP(t, g, token, "tools/call", name, `{}`))
			if !refused.IsError || len(refused.Content) != 1 || !strings.Contains(refused.Content[0].Text, name) || !strings.Contains(refused.Content[0].Text, "describe") {
				t.Fatal("write did not reject missing arguments with a discovery hint")
			}
		})
	}

	for _, tool := range []string{"read", "describe"} {
		result := sendMCP(t, g, token, "tools/call", tool, `{"entity":"unknown_entity"}`)
		var envelope struct {
			Result struct {
				IsError bool
				Data    struct{ Error query.ReadError } `json:"structuredContent"`
			}
		}
		if err := json.Unmarshal([]byte(result.body), &envelope); err != nil || !envelope.Result.IsError ||
			envelope.Result.Data.Error.Code != "invalid_arguments" || strings.Contains(envelope.Result.Data.Error.Message, "Call describe") {
			t.Fatalf("%s unknown entity: %s", tool, result.body)
		}
		for _, entity := range listing["read"].InputSchema.Properties["entity"].Enum {
			if !strings.Contains(envelope.Result.Data.Error.Message, entity.(string)) {
				t.Fatalf("%s unknown entity response omits %s", tool, entity)
			}
		}
	}
	read := listing["read"].InputSchema
	if !slices.Contains(read.Properties["entity"].Enum, "orders") {
		t.Fatal("orders is absent from the compact listing")
	}
	order := describeMCPArguments(t, g, token, `{"entity":"orders"}`)
	if item := order.Relations["items"]; item != (query.ReadRelation{Target: "order_items", Cardinality: "many", DefaultLimit: 10}) {
		t.Fatalf("items relation = %+v", item)
	}
	items := describeMCPArguments(t, g, token, `{"entity":"orders","relation":["items"]}`)
	itemSchema := items.InputSchema
	if !slices.Equal(itemSchema.Properties["relation"].Enum, []any{"items"}) || slices.Contains(itemSchema.Required, "limit") || items.Relations["product"].DefaultLimit != 1 {
		t.Fatal("describe did not return the item selector and its direct relations")
	}
	product := describeMCPArguments(t, g, token, `{"entity":"orders","relation":["items","product"]}`)
	if !slices.Equal(product.InputSchema.Properties["relation"].Enum, []any{"product"}) || product.InputSchema.Properties["fields"].Items == nil {
		t.Fatal("describe did not return the requested product selector")
	}
	readAccount := order.InputSchema.Properties["accounts"].Items.Enum[0].(string)
	path := []*jsonschema.Schema{order.InputSchema, itemSchema}
	readArgs := parityRequest(t, path, readAccount, parityFields(t, itemSchema)[:1])
	readArgs["id"] = 42
	delete(readArgs["include"].([]any)[0].(map[string]any), "limit")
	page := readMCP(t, g, token, mcpArgumentJSON(t, readArgs))
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("discovered include returned %+v", page)
	}
	var row map[string]any
	if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
		t.Fatal(err)
	}
	if items := readChildPage(t, row, "items"); len(items.Rows) != 2 || *items.HasMore {
		t.Fatal("read result lacks the discovered item collection")
	}

	readArgs["include"].([]any)[0].(map[string]any)["limit"] = 1
	page = readMCP(t, g, token, mcpArgumentJSON(t, readArgs))
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("limited collection returned %+v", page)
	}
	if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
		t.Fatal(err)
	}
	if items := readChildPage(t, row, "items"); len(items.Rows) != 1 || !*items.HasMore {
		t.Fatalf("limited collection did not return one row with has_more: %s", page.Rows[0].Data)
	}

	brand := listing["create_brand"]
	full := describeMCPSchema(t, g, token, "tool", brand.Name)
	body := full.Defs[strings.TrimPrefix(full.Properties["body"].Ref, "#/$defs/")]
	var field string
	for _, part := range body.AllOf {
		for name, property := range part.Properties {
			if property.Type == "string" {
				field = name
			}
		}
	}
	if field == "" {
		t.Fatal("the described brand body has no string field")
	}
	writeArgs := map[string]any{"account": full.Properties["account"].Enum[0], "idempotency_key": "discovery-fixture", "body": map[string]any{field: "Fictional brand"}}
	validator, err := full.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := validator.Validate(writeArgs); err != nil {
		t.Fatal(err)
	}
	checkMCPWrite(t, sendMCP(t, g, token, "tools/call", brand.Name, mcpArgumentJSON(t, writeArgs)), account, http.StatusOK, "")
}

func mcpArgumentJSON(t *testing.T, args map[string]any) string {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
