package mcp

import (
	"context"
	"encoding/json"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

type Writer interface {
	WriteTool(context.Context, *policy.Credential, proxy.ToolWrite) (*olist.Response, proxy.Report, string)
}

type writeResult struct {
	Account string              `json:"account,omitempty"`
	Filters map[string][]string `json:"filters,omitempty"`
	Status  int                 `json:"status"`
	Code    string              `json:"code,omitempty"`
	Message string              `json:"message,omitempty"`
	Body    json.RawMessage     `json:"body,omitempty"`
}

func presentWrite(res *olist.Response, report proxy.Report, message string) *sdk.CallToolResult {
	result := writeResult{Account: report.Account, Filters: report.FixedFilters, Status: report.Status, Code: report.Code, Message: message}
	if res != nil && res.Status == http.StatusForbidden {
		result.Code = "permission_denied"
		result.Message = "Olist denied this operation. Ask the account administrator to check the application permissions in Olist and authorize the account again."
		response, _, _ := encodeResult(result, true)
		return response
	}
	if res != nil && len(res.Body) > 0 && len(res.Body) <= maxResultBytes {
		if json.Valid(res.Body) {
			result.Body = res.Body
		} else {
			result.Body, _ = json.Marshal(string(res.Body))
		}
	}
	isError := res == nil || res.Status >= http.StatusBadRequest
	response, size, err := encodeResult(result, isError)
	if err == nil && size <= maxResultBytes && (res == nil || len(res.Body) <= maxResultBytes) {
		return response
	}
	result.Body = nil
	result.Message = "The Olist response body exceeds the MCP size limit. The status records the write outcome."
	result.Filters = nil
	response, _, _ = encodeResult(result, isError)
	return response
}
