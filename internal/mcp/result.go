package mcp

import (
	"encoding/json"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/query"
)

const maxResultBytes = query.MaxResultBytes

func toolError(message string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: message}}}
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
