package mcp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/server"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

//go:embed write_descriptions.tsv
var descriptionsTSV string

type writeTool struct {
	spec tool
	op   catalog.Operation
}

func writeTools() []writeTool {
	rows, err := parseTSVRows(descriptionsTSV, 2)
	if err != nil {
		panic(err)
	}
	descriptions := make(map[string]string, len(rows))
	for _, fields := range rows {
		descriptions[fields[0]] = fields[1]
	}
	var result []writeTool
	for _, op := range catalog.Operations() {
		if !op.MirrorWrite() {
			continue
		}
		name, _ := vocabulary.English(vocabulary.Operation, "", op.ID)
		description := descriptions[name]
		if description == "" {
			panic("missing MCP write description: " + op.ID)
		}
		delete(descriptions, name)
		result = append(result, writeTool{spec: tool{name: name, description: description, operation: op.ID, write: true}, op: op})
	}
	if len(descriptions) != 0 {
		panic("unused MCP write descriptions")
	}
	return result
}

func registerWriteTools(tools *tools, service *sdk.Server) {
	for _, mutation := range writeTools() {
		schema := mutation.schema()
		var files map[string]bool
		if mutation.op.WriteMedia == multipartMedia {
			files = multipartFields(schema)
		}
		mutation.spec.fullSchema = describeWriteSchema(schema)
		resolved, err := schema.Resolve(nil)
		if err != nil {
			panic(err)
		}
		validation := *schema
		validation.Properties = maps.Clone(schema.Properties)
		if body := schema.Properties["body"]; body != nil {
			validation.Properties["body"] = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{body, {Type: "string"}}}
		}
		listing := compactWriteSchema(schema)
		if schema.Properties["body"] != nil {
			listing.Properties["body"] = compactWriteArg{}
		}
		destructive := destructiveHint([]catalog.Operation{mutation.op})
		annotations := &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true}
		registerTool(tools, service, mutation.spec, &validation, listing, annotations, func(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
			var data map[string]any
			if err := json.Unmarshal(raw, &data); err != nil {
				return mutation.spec.invalidArguments()
			}
			if _, ok := data["body"].(string); ok {
				var fields map[string]json.RawMessage
				if json.Unmarshal(raw, &fields) != nil {
					return mutation.spec.invalidArguments()
				}
				body, err := decodeWriteBody(fields["body"])
				var dataBody any
				if err != nil || json.Unmarshal(body, &dataBody) != nil {
					return mutation.spec.invalidArguments()
				}
				data["body"] = dataBody
				if resolved.Validate(data) != nil {
					return mutation.spec.invalidArguments()
				}
			}
			input, err := mutation.request(raw, files)
			if err != nil {
				return mutation.spec.invalidArguments()
			}
			cred, _ := proxy.CredentialFromContext(ctx)
			res, report, message := tools.writer.WriteTool(ctx, cred, input)
			report.Route = mutation.spec.name
			server.Report(ctx, report)
			return presentWrite(res, report, message)
		})
	}
}

func (spec tool) invalidArguments() *sdk.CallToolResult {
	if spec.write {
		return toolError("invalid arguments for " + spec.name + ". Call describe with this tool name for its input schema.")
	}
	return toolError("invalid arguments")
}

type compactWriteInput struct {
	Type       string                     `json:"type"`
	Required   []string                   `json:"required"`
	Properties map[string]compactWriteArg `json:"properties"`
}

type compactWriteArg struct {
	Type any `json:"type,omitempty"`
}

func compactWriteSchema(full *jsonschema.Schema) compactWriteInput {
	compact := compactWriteInput{Type: full.Type, Required: full.Required, Properties: make(map[string]compactWriteArg, len(full.Properties))}
	for name, property := range full.Properties {
		var typ any
		switch {
		case name == "account", name == "idempotency_key", name == "id":
			// The full schema has these common types. Empty objects keep the listing small.
		case property.Types != nil:
			typ = property.Types
		case property.Type != "":
			typ = property.Type
		default:
			walkSchemaBranches(full, property, func(part *jsonschema.Schema) {
				if typ == nil && part.Type != "" {
					typ = part.Type
				}
			})
		}
		compact.Properties[name] = compactWriteArg{Type: typ}
	}
	return compact
}

func describeWriteSchema(full *jsonschema.Schema) *jsonschema.Schema {
	if len(full.Defs) < 2 {
		return full
	}
	result := *full
	result.Defs = maps.Clone(full.Defs)
	shapes := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(full.Defs)) {
		encoded, err := json.Marshal(full.Defs[name])
		if err != nil {
			panic(err)
		}
		shape := string(encoded)
		if canonical, ok := shapes[shape]; ok {
			// Catalog references point to top-level definitions by name.
			// Keep each name so other references retain their targets.
			pointer := strings.NewReplacer("~", "~0", "/", "~1").Replace(canonical)
			result.Defs[name] = &jsonschema.Schema{Ref: "#/$defs/" + pointer}
		} else {
			shapes[shape] = name
		}
	}
	return &result
}

func (mutation writeTool) schema() *jsonschema.Schema {
	op := mutation.op
	schema := &jsonschema.Schema{Properties: make(map[string]*jsonschema.Schema)}
	if op.WriteSchema != "" {
		if err := json.Unmarshal([]byte(op.WriteSchema), schema); err != nil {
			panic(fmt.Errorf("%s request schema: %w", op.ID, err))
		}
		if op.BodyRequired {
			schema.Required = append(schema.Required, "body")
		}
	}
	schema.Type = "object"
	schema.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	schema.Properties["account"] = &jsonschema.Schema{Type: "string", Description: "One granted account slug."}
	schema.Properties["idempotency_key"] = &jsonschema.Schema{Type: "string", Pattern: writes.KeyPattern, Description: "Generate one key for each intended write. Reuse it with the same arguments on retry."}
	schema.Required = append(schema.Required, "account", "idempotency_key")
	for _, p := range op.PathParams {
		name := pathArgument(op, p.Name)
		schema.Properties[name] = &jsonschema.Schema{Type: "integer", Minimum: new(1.0), Description: "Positive Olist ID within the selected account."}
		schema.Required = append(schema.Required, name)
	}
	if len(op.Query) != 0 {
		query := &jsonschema.Schema{Type: "object", Properties: make(map[string]*jsonschema.Schema), AdditionalProperties: schema.AdditionalProperties}
		for _, p := range op.Query {
			name := reviewedName(vocabulary.Query, op.ID, p.Name)
			query.Properties[name] = parameterSchema(op, p)
			if p.Required {
				query.Required = append(query.Required, name)
			}
		}
		schema.Properties["query"] = query
		if len(query.Required) != 0 {
			schema.Required = append(schema.Required, "query")
		}
	}
	return schema
}

func parameterSchema(op catalog.Operation, p catalog.Parameter) *jsonschema.Schema {
	schema := &jsonschema.Schema{Type: p.Type, Description: op.EnglishQueryDescription(p.Name)}
	for _, value := range p.Enum {
		var item any = value
		if p.Type != "string" {
			if err := json.Unmarshal([]byte(value), &item); err != nil {
				panic(err)
			}
		}
		schema.Enum = append(schema.Enum, item)
	}
	if p.Array {
		return &jsonschema.Schema{Type: "array", Items: schema, MinItems: new(1)}
	}
	return schema
}

func pathArgument(op catalog.Operation, name string) string {
	if len(op.PathParams) == 1 {
		return "id"
	}
	return reviewedName(vocabulary.PathParameter, op.Path, name)
}

func reviewedName(kind vocabulary.Kind, scope, name string) string {
	if english, ok := vocabulary.English(kind, scope, name); ok {
		return english
	}
	panic("missing MCP argument name: " + scope + " " + name)
}

func (mutation writeTool) request(raw json.RawMessage, files map[string]bool) (proxy.ToolWrite, error) {
	var args struct {
		Account string                     `json:"account"`
		Key     string                     `json:"idempotency_key"`
		Body    json.RawMessage            `json:"body"`
		Query   map[string]json.RawMessage `json:"query"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return proxy.ToolWrite{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return proxy.ToolWrite{}, err
	}
	op := mutation.op
	path := op.Path
	for _, p := range op.PathParams {
		var id int64
		if err := json.Unmarshal(fields[pathArgument(op, p.Name)], &id); err != nil || id < 1 {
			return proxy.ToolWrite{}, fmt.Errorf("invalid path ID")
		}
		path = strings.Replace(path, "{"+p.Name+"}", strconv.FormatInt(id, 10), 1)
	}
	query := make(url.Values, len(args.Query))
	for _, p := range op.Query {
		value, ok := args.Query[reviewedName(vocabulary.Query, op.ID, p.Name)]
		if !ok {
			continue
		}
		values := []json.RawMessage{value}
		if p.Array {
			if err := json.Unmarshal(value, &values); err != nil {
				return proxy.ToolWrite{}, err
			}
		}
		for _, value := range values {
			text := string(value)
			if p.Type == "string" {
				if err := json.Unmarshal(value, &text); err != nil {
					return proxy.ToolWrite{}, err
				}
			}
			query.Add(p.Name, text)
		}
	}
	input := proxy.ToolWrite{OperationID: op.ID, Path: path, Account: args.Account, Key: args.Key, Query: query}
	if len(args.Body) == 0 {
		return input, nil
	}
	bodyBytes, err := decodeWriteBody(args.Body)
	if err != nil {
		return proxy.ToolWrite{}, err
	}
	args.Body = bodyBytes
	if op.WriteMedia == multipartMedia {
		body, media, err := encodeMultipart(args.Body, files)
		input.Body, input.ContentType = body, media
		return input, err
	}
	var body bytes.Buffer
	if err := json.Compact(&body, args.Body); err != nil {
		return proxy.ToolWrite{}, err
	}
	input.Body, input.ContentType = body.Bytes(), op.WriteMedia
	return input, nil
}

func isJSONString(raw []byte) bool {
	return len(raw) > 0 && raw[0] == '"'
}

func decodeWriteBody(raw json.RawMessage) (json.RawMessage, error) {
	if isJSONString(raw) {
		var decoded string
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, err
		}
		raw = json.RawMessage(decoded)
	}
	if len(raw) > writes.MaxBodyBytes {
		return nil, fmt.Errorf("body too large")
	}
	return raw, nil
}
