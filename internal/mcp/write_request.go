package mcp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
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
	descriptions := make(map[string]string)
	for _, row := range strings.Split(strings.TrimSpace(descriptionsTSV), "\n") {
		name, description, ok := strings.Cut(row, "\t")
		if !ok || name == "" || description == "" || descriptions[name] != "" {
			panic("invalid MCP write description row: " + row)
		}
		descriptions[name] = description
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
		op := mutation.op
		destructive := op.Method == http.MethodDelete || op.Method == http.MethodPut || op.Method == http.MethodPatch ||
			strings.Contains(op.Path, "/estornar") || strings.HasSuffix(op.Path, "/cancelar")
		annotations := &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true}
		registerTool(tools, service, mutation.spec, schema, annotations, func(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
			input, err := mutation.request(raw, files)
			if err != nil {
				return toolError("invalid arguments")
			}
			cred, _ := proxy.CredentialFromContext(ctx)
			res, report, message := tools.writer.WriteTool(ctx, cred, input)
			report.Route = mutation.spec.name
			server.Report(ctx, report)
			return presentWrite(res, report, message)
		})
	}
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
			query.Properties[name] = parameterSchema(p)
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

func parameterSchema(p catalog.Parameter) *jsonschema.Schema {
	schema := &jsonschema.Schema{Type: p.Type, Description: p.Description}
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
