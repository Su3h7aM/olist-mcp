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
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const describeTool = "describe"

func (t *tools) registerDescribe(service *sdk.Server) {
	spec := tool{name: describeTool, description: "Get the full input schema for one read entity or tool. Supply either entity or tool. Use relation with entity to describe one include path."}
	schema := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"entity":   {Type: "string"},
			"tool":     {Type: "string"},
			"relation": {Type: "array", Items: &jsonschema.Schema{Type: "string"}, MinItems: new(1), Description: "Relation names from the root to the include."},
		},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		OneOf: []*jsonschema.Schema{
			{Required: []string{"entity"}, Not: &jsonschema.Schema{Required: []string{"tool"}}},
			{Required: []string{"tool"}, Not: &jsonschema.Schema{Required: []string{"relation"}}},
		},
	}
	registerTool(t, service, spec, schema, schema,
		&sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)}, t.describe)
}

func (t *tools) describe(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
	var args struct {
		Entity   *string  `json:"entity"`
		Tool     *string  `json:"tool"`
		Relation []string `json:"relation"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return toolError("invalid arguments")
	}
	credential, _ := proxy.CredentialFromContext(ctx)
	var schema any
	if args.Entity != nil {
		var entities []string
		if t.typed.Reader != nil {
			if granted := t.typed.Reader.DescribeRead(credential, *args.Entity, args.Relation...); granted != nil {
				schema = granted
			} else {
				entities = t.typed.Reader.ReadEntities(credential)
			}
		}
		if schema == nil {
			problem := query.UnavailableReadEntity(entities)
			if len(args.Relation) != 0 && slices.Contains(entities, *args.Entity) {
				problem.Message = "Select an allowed relation path from the entity schema."
			}
			report := proxy.Report{Route: describeTool}
			result := typedReadError(&report, problem)
			server.Report(ctx, report)
			return result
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
