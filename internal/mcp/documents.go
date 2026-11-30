package mcp

import (
	"context"
	"encoding/json"
	"mime"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const documentTool = "read_document"

type DocumentReader interface {
	ReadDocument(context.Context, *policy.Credential, string, string, url.Values) (*olist.Response, proxy.Report, string)
}

func (t *tools) registerDocuments(service *sdk.Server) {
	spec := tool{name: documentTool}
	schema := documentInput()
	registerTool(t, service, spec, schema, schema,
		&sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)}, t.readDocument)
}

func documentInput() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object", Required: []string{"kind", "account", "owner_id"},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		Properties: map[string]*jsonschema.Schema{
			"kind":     {Type: "string"},
			"account":  {Type: "string", Description: "One granted account slug."},
			"owner_id": {Type: "integer", Minimum: new(1.0), Description: "Invoice, shipment group or shipment ID."},
			"group_id": {Type: "integer", Minimum: new(1.0), Description: "Parent group ID for a shipment."},
			"query":    {Type: "object", AdditionalProperties: &jsonschema.Schema{Type: "string"}},
		},
	}
}

func documentSchemas(credential *policy.Credential) (full, compact *jsonschema.Schema, description string) {
	compact = documentInput()
	delete(compact.Properties, "group_id")
	delete(compact.Properties, "query")
	full = &jsonschema.Schema{Type: "object"}
	var kinds []string
	for _, document := range catalog.Documents() {
		op, _ := catalog.ByID(document.OperationID)
		spec := tool{operation: op.ID}
		accounts := slices.Sorted(spec.grantedAccounts(credential))
		if len(accounts) == 0 {
			continue
		}
		schema := documentInput()
		schema.Properties["kind"].Const = new(any(document.Kind))
		for _, account := range accounts {
			schema.Properties["account"].Enum = append(schema.Properties["account"].Enum, account)
		}
		if len(op.PathParams) > 1 {
			compact.Properties["group_id"] = schema.Properties["group_id"]
			schema.Required = append(schema.Required, "group_id")
		} else {
			delete(schema.Properties, "group_id")
		}
		if len(op.Query) == 0 {
			delete(schema.Properties, "query")
		} else {
			compact.Properties["query"] = &jsonschema.Schema{Type: "object"}
			properties := make(map[string]*jsonschema.Schema, len(op.Query))
			for _, parameter := range op.Query {
				properties[parameter.Name] = parameterSchema(op, parameter)
			}
			schema.Properties["query"].Properties = properties
			schema.Properties["query"].AdditionalProperties = schema.AdditionalProperties
		}
		full.OneOf = append(full.OneOf, schema)
		compact.Properties["kind"].Enum = append(compact.Properties["kind"].Enum, document.Kind)
		kinds = append(kinds, document.Kind)
	}
	if len(kinds) == 0 {
		return nil, nil, ""
	}
	return full, compact, "Get a live document. Kinds: " + strings.Join(kinds, ", ") + ". Call describe with tool read_document for its full schema."
}

func (t *tools) readDocument(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
	report := proxy.Report{Route: documentTool}
	defer func() { server.Report(ctx, report) }()
	var args struct {
		Kind    string            `json:"kind"`
		Account string            `json:"account"`
		OwnerID int64             `json:"owner_id"`
		GroupID int64             `json:"group_id"`
		Query   map[string]string `json:"query"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || args.OwnerID <= 0 {
		report.Code = "invalid_arguments"
		return toolError("invalid arguments for read_document")
	}
	credential, _ := proxy.CredentialFromContext(ctx)
	for _, document := range catalog.Documents() {
		if document.Kind != args.Kind {
			continue
		}
		op, _ := catalog.ByID(document.OperationID)
		if !(tool{operation: op.ID}).allowed(credential, args.Account) {
			break
		}
		if (len(op.PathParams) > 1) != (args.GroupID > 0) || len(op.Query) == 0 && args.Query != nil {
			report.Code = "invalid_arguments"
			return toolError("invalid arguments for read_document. Call describe for the input schema.")
		}
		path := op.Path
		for index, param := range op.PathParams {
			id := args.OwnerID
			if index < len(op.PathParams)-1 {
				id = args.GroupID
			}
			path = strings.Replace(path, "{"+param.Name+"}", strconv.FormatInt(id, 10), 1)
		}
		parameters := make(url.Values, len(args.Query))
		for name, value := range args.Query {
			parameters.Set(name, value)
		}
		res, outcome, message := t.documents.ReadDocument(ctx, credential, path, args.Account, parameters)
		report = outcome
		report.Route = documentTool
		if res == nil {
			if report.Code == "route_not_allowed" || report.Code == "not_found" {
				break
			}
			return typedReadError(&report, query.ReadError{Code: report.Code, Message: message})
		}
		return presentDocument(&report, document, path, res)
	}
	return typedReadError(&report, query.ReadError{Code: "not_found", Message: "The document does not exist."})
}

func presentDocument(report *proxy.Report, document catalog.Document, path string, res *olist.Response) *sdk.CallToolResult {
	tooLarge := func() *sdk.CallToolResult {
		return typedReadError(report, query.ReadError{Code: "response_too_large", Message: "Download this document through the HTTP API."})
	}
	if len(res.Body) > maxResultBytes {
		return tooLarge()
	}
	result := &sdk.CallToolResult{}
	if document.Binary() {
		mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		uri := url.URL{Scheme: "olist-document", Host: report.Account, Path: path}
		result.Content = []sdk.Content{&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{
			URI: uri.String(), MIMEType: mediaType, Blob: res.Body,
		}}}
	} else {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(res.Body, &fields)
		account, _ := json.Marshal(report.Account)
		body := map[string]json.RawMessage{"account": account}
		for _, field := range document.JSONFields {
			if raw := fields[field.Name]; raw != nil {
				name := field.Label
				if name == "" {
					name = field.Name
				}
				body[name] = raw
			}
		}
		data, _ := json.Marshal(body)
		result.Content = []sdk.Content{&sdk.TextContent{Text: string(data)}}
	}
	wire, err := json.Marshal(result)
	if err != nil || len(wire) > maxResultBytes {
		return tooLarge()
	}
	return result
}

func documentsAvailable(credential *policy.Credential) bool {
	for _, document := range catalog.Documents() {
		if (tool{operation: document.OperationID}).available(credential) {
			return true
		}
	}
	return false
}
