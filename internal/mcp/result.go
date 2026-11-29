package mcp

import (
	"bytes"
	"encoding/json"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/labels"
	"github.com/Su3h7aM/olist-mcp/internal/query"
)

const maxResultBytes = 128 << 10

type toolResult struct {
	Accounts []accountResult `json:"accounts"`
	Complete *bool           `json:"complete,omitempty"`
	Message  string          `json:"message,omitempty"`
}

type accountResult struct {
	Account   string              `json:"account"`
	Filters   map[string][]string `json:"filters"`
	Error     *readError          `json:"error,omitempty"`
	Rows      []json.RawMessage   `json:"rows"`
	Complete  *bool               `json:"complete,omitempty"`
	PageSize  int                 `json:"page_size,omitempty"`
	AfterID   int64               `json:"after_id,omitempty"`
	NextID    int64               `json:"next_after_id,omitempty"`
	Truncated bool                `json:"truncated,omitempty"`
}

type readError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int64  `json:"retry_after_seconds,omitempty"`
}

func toolError(message string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: message}}}
}

func invalidRead(code, message string) *sdk.CallToolResult {
	response, _, _ := encodeResult(map[string]readError{"error": {Code: code, Message: message}}, true)
	return response
}

func boundedResult(result toolResult) *sdk.CallToolResult {
	failed := false
	for _, account := range result.Accounts {
		failed = failed || account.Error != nil
	}
	response, size, err := encodeResult(result, failed)
	if err == nil && size <= maxResultBytes {
		return response
	}
	result.Complete = nil
	result.Message = "response too large. Select fewer accounts or use a smaller page size."
	for index := range result.Accounts {
		account := &result.Accounts[index]
		account.Rows = []json.RawMessage{}
		account.Complete, account.NextID, account.Truncated = nil, 0, true
		if account.Error == nil {
			account.Error = readFailure("response_too_large", 0)
		}
	}
	response, size, err = encodeResult(result, true)
	if err != nil || size > maxResultBytes {
		return toolError("response too large")
	}
	return response
}

func encodeResult(result any, isError bool) (*sdk.CallToolResult, int, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return nil, 0, err
	}
	response := &sdk.CallToolResult{
		StructuredContent: json.RawMessage(data), IsError: isError,
		Content: []sdk.Content{&sdk.TextContent{Text: string(data)}},
	}
	wire, err := json.Marshal(response)
	return response, len(wire), err
}

func resourceLabel(resource query.AgentResource, name, code string) string {
	return labels.Lookup(labelResource(resource), name, code).Label
}

func labelResource(resource query.AgentResource) string {
	switch resource {
	case query.AgentOrders:
		return "pedidos"
	case query.AgentContacts:
		return "contatos"
	case query.AgentProducts:
		return "produtos"
	}
	return ""
}

func (spec tool) present(rows []json.RawMessage) []json.RawMessage {
	if spec.summary || len(rows) == 0 {
		return rows
	}
	resource := labelResource(spec.resource)
	lookup := make(map[string]func(string) string)
	for _, field := range labels.Default().Fields(resource) {
		lookup[field.Name] = func(code string) string { return labels.Lookup(resource, field.Name, code).Label }
	}
	var schema string
	if spec.detail {
		switch spec.resource {
		case query.AgentOrders:
			schema = "ObterPedidoModelResponse"
		case query.AgentProducts:
			schema = "ObterProdutoModelResponse"
		}
	}
	for _, field := range labels.Default().SchemaFields(schema) {
		lookup[field.Name] = func(code string) string { return labels.LookupSchema(schema, field.Name, code).Label }
	}
	for index, row := range rows {
		var object map[string]any
		decoder := json.NewDecoder(bytes.NewReader(row))
		decoder.UseNumber()
		if err := decoder.Decode(&object); err != nil {
			continue
		}
		labelObject(object, "", lookup)
		if encoded, err := json.Marshal(object); err == nil {
			rows[index] = encoded
		}
	}
	return rows
}

func labelObject(object any, path string, lookup map[string]func(string) string) {
	switch object := object.(type) {
	case map[string]any:
		for name, value := range object {
			key := strings.TrimPrefix(path+"."+name, ".")
			if label := lookup[key]; label != nil {
				switch code := value.(type) {
				case string:
					object[name] = label(code)
				case json.Number:
					object[name] = label(code.String())
				}
			} else {
				labelObject(value, key, lookup)
			}
		}
	case []any:
		for _, item := range object {
			labelObject(item, path, lookup)
		}
	}
}
