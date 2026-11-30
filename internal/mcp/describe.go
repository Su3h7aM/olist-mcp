package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const describeTool = "describe"

func (t *tools) registerDescribe(service *sdk.Server) {
	spec := tool{name: describeTool, description: "Get the full input schema for one read entity or tool. Supply either entity or tool."}
	schema := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"entity": {Type: "string"},
			"tool":   {Type: "string"},
		},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		OneOf: []*jsonschema.Schema{
			{Required: []string{"entity"}},
			{Required: []string{"tool"}},
		},
	}
	registerTool(t, service, spec, schema, schema,
		&sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)}, t.describe)
}

func (t *tools) describe(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
	var args struct {
		Entity *string `json:"entity"`
		Tool   *string `json:"tool"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return toolError("invalid arguments")
	}
	credential, _ := proxy.CredentialFromContext(ctx)
	var schema any
	if args.Entity != nil && t.typed.Reader != nil {
		if granted := t.typed.Reader.DescribeRead(credential, *args.Entity); granted != nil {
			schema = granted
		}
	}
	if args.Tool != nil {
		if *args.Tool == documentTool && t.documents != nil {
			if granted, _, _ := documentSchemas(credential); granted != nil {
				schema = granted
			}
		} else if granted := t.byName[*args.Tool].describeWrite(credential); granted != nil {
			schema = granted
		}
	}
	if schema == nil {
		server.Report(ctx, proxy.Report{Route: describeTool, Code: "schema_unavailable"})
		return toolError("schema unavailable")
	}
	result, _, err := encodeResult(map[string]any{"input_schema": schema}, false)
	if err != nil {
		server.Report(ctx, proxy.Report{Route: describeTool, Code: "schema_unavailable", Cause: err})
		return toolError("schema unavailable")
	}
	server.Report(ctx, proxy.Report{Route: describeTool})
	return result
}

func (spec tool) describeWrite(credential *policy.Credential) *jsonschema.Schema {
	if !spec.write {
		return nil
	}
	var accounts []any
	for _, slug := range slices.Sorted(spec.grantedAccounts(credential)) {
		accounts = append(accounts, slug)
	}
	if len(accounts) == 0 {
		return nil
	}
	result := *spec.fullSchema
	result.Properties = maps.Clone(result.Properties)
	account := *result.Properties["account"]
	account.Enum = accounts
	result.Properties["account"] = &account
	return &result
}
