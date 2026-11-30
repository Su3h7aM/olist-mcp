package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"net/http"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

type Accounts interface {
	BySlug(context.Context, string) (accounts.Account, error)
}

type tools struct {
	typed     TypedRead
	accounts  Accounts
	writer    Writer
	documents DocumentReader
	byName    map[string]tool
}

type tool struct {
	name, title, description, operation string
	write                               bool
	fullSchema                          *jsonschema.Schema
}

func New(typed TypedRead, accounts Accounts, writer Writer, documents DocumentReader, origin string) (http.Handler, error) {
	service := sdk.NewServer(&sdk.Implementation{Name: "olist-erp", Version: "0.1.0"}, &sdk.ServerOptions{
		GetSessionID: func() string { return "" },
		Capabilities: &sdk.ServerCapabilities{
			Logging: &sdk.LoggingCapabilities{},
			Tools:   &sdk.ToolCapabilities{},
		},
	})
	tools := &tools{typed: typed, accounts: accounts, writer: writer, documents: documents, byName: make(map[string]tool)}
	tools.registerTypedRead(service)
	if writer != nil {
		registerWriteTools(tools, service)
	}
	if documents != nil {
		tools.registerDocuments(service)
	}
	if typed.Reader != nil || writer != nil || documents != nil {
		tools.registerDescribe(service)
	}
	service.AddReceivingMiddleware(tools.filterTools)
	return transport(service, tools.byName, origin)
}

func registerTool(tools *tools, service *sdk.Server, spec tool, validation *jsonschema.Schema, listing any, annotations *sdk.ToolAnnotations, call func(context.Context, json.RawMessage) *sdk.CallToolResult) {
	resolved, err := validation.Resolve(nil)
	if err != nil {
		panic(err)
	}
	tools.byName[spec.name] = spec
	service.AddTool(&sdk.Tool{
		Name: spec.name, Title: spec.title, Description: spec.description, InputSchema: listing,
		Annotations: annotations,
	}, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		raw := request.Params.Arguments
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil || data == nil || resolved.Validate(data) != nil {
			return spec.invalidArguments(), nil
		}
		return call(ctx, raw), nil
	})
}

func (t *tools) filterTools(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, request sdk.Request) (sdk.Result, error) {
		credential, _ := proxy.CredentialFromContext(ctx)
		switch request := request.(type) {
		case *sdk.ListToolsRequest:
			if request.Params != nil && request.Params.Cursor != "" {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "tool list has one page"}
			}
			result, err := next(ctx, method, request)
			if err != nil {
				return nil, err
			}
			list := &toolList{Tools: []any{}}
			for _, item := range result.(*sdk.ListToolsResult).Tools {
				spec := t.byName[item.Name]
				if item.Name == readTool {
					if schema := t.typed.Reader.ReadSchema(credential); schema != nil {
						listed := *item
						listed.InputSchema = objectInputSchema(schema)
						list.Tools = append(list.Tools, &listed)
					}
					continue
				}
				if item.Name == documentTool {
					if _, schema, description := documentSchemas(credential); schema != nil {
						listed := *item
						listed.InputSchema, listed.Description = objectInputSchema(schema), description
						list.Tools = append(list.Tools, &listed)
					}
					continue
				}
				if t.available(spec, credential) {
					list.Tools = append(list.Tools, spec.listing(item))
				}
			}
			return list, nil
		case *sdk.CallToolRequest:
			if request.Params == nil {
				return toolError("invalid arguments"), nil
			}
			spec, known := t.byName[request.Params.Name]
			if !known || !t.available(spec, credential) {
				server.Report(ctx, proxy.Report{Code: "tool_unavailable"})
				return toolError("tool unavailable"), nil
			}
			server.Report(ctx, proxy.Report{Route: spec.name, OperationID: spec.operation, Code: "invalid_arguments"})
		}
		return next(ctx, method, request)
	}
}

type toolList struct {
	sdk.ListToolsResult
	Tools []any `json:"tools"`
}

type writeListing struct {
	*sdk.Tool
	Annotations struct {
		DestructiveHint *bool `json:"destructiveHint"`
		IdempotentHint  bool  `json:"idempotentHint"`
	} `json:"annotations"`
}

func (spec tool) listing(item *sdk.Tool) any {
	if !spec.write {
		return item
	}
	listing := writeListing{Tool: item}
	listing.Annotations.DestructiveHint = item.Annotations.DestructiveHint
	listing.Annotations.IdempotentHint = item.Annotations.IdempotentHint
	return listing
}

func (spec tool) available(credential *policy.Credential) bool {
	for range spec.grantedAccounts(credential) {
		return true
	}
	return false
}

func (spec tool) grantedAccounts(credential *policy.Credential) iter.Seq[string] {
	return func(yield func(string) bool) {
		if credential == nil {
			return
		}
		for slug := range credential.Accounts {
			if spec.allowed(credential, slug) && !yield(slug) {
				return
			}
		}
	}
}

func (spec tool) allowed(credential *policy.Credential, slug string) bool {
	_, err := policy.Authorize(credential, policy.Request{OperationID: spec.operation, Accounts: []string{slug}})
	return err == nil
}

func (t *tools) available(spec tool, credential *policy.Credential) bool {
	switch spec.name {
	case readTool:
		return t.typed.Reader.ReadSchema(credential) != nil
	case documentTool:
		return documentsAvailable(credential)
	case describeTool:
		if t.documents != nil && documentsAvailable(credential) {
			return true
		}
		if t.typed.Reader != nil && t.typed.Reader.ReadSchema(credential) != nil {
			return true
		}
		for _, candidate := range t.byName {
			if candidate.write && candidate.available(credential) {
				return true
			}
		}
		return false
	default:
		return spec.available(credential)
	}
}

// Some MCP clients require objects for subschemas. Rewrite boolean schemas
// for discovery only, since describe results and call validation use the originals.
func objectInputSchema(schema any) any {
	encoded, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		panic(err)
	}
	return replaceBooleanSchemas(value)
}

func replaceBooleanSchemas(value any) any {
	switch schema := value.(type) {
	case bool:
		if schema {
			return map[string]any{}
		}
		return map[string]any{"not": map[string]any{}}
	case map[string]any:
		for key, value := range schema {
			switch key {
			case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
				children := value.(map[string]any)
				for name, child := range children {
					children[name] = replaceBooleanSchemas(child)
				}
			case "oneOf", "anyOf", "allOf", "prefixItems":
				children := value.([]any)
				for index, child := range children {
					children[index] = replaceBooleanSchemas(child)
				}
			case "items", "additionalItems", "unevaluatedItems", "contains", "additionalProperties", "unevaluatedProperties",
				"propertyNames", "not", "if", "then", "else", "contentSchema":
				schema[key] = replaceBooleanSchemas(value)
			}
		}
	}
	return value
}
