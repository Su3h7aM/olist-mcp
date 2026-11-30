package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

type mcpClient struct {
	client *http.Client
	token  string
}

type mcpResult struct {
	IsError           bool
	StructuredContent json.RawMessage
}

type schemaNode struct {
	Properties map[string]json.RawMessage
}

func (c mcpClient) describe(ctx context.Context, kind, name string) (*schemaNode, error) {
	var result mcpResult
	if err := c.request(ctx, "tools/call", "describe", map[string]any{kind: name}, &result); err != nil {
		return nil, err
	}
	var details struct {
		InputSchema *schemaNode `json:"input_schema"`
	}
	if result.IsError || json.Unmarshal(result.StructuredContent, &details) != nil || details.InputSchema == nil {
		return nil, errors.New("cannot discover the full MCP input schema")
	}
	return details.InputSchema, nil
}

type schemaProperty struct {
	Enum     []json.RawMessage
	Required []string
}

func (s *schemaNode) property(name string) schemaProperty {
	var property schemaProperty
	_ = json.Unmarshal(s.Properties[name], &property)
	return property
}

type sandboxTool struct {
	Name        string
	InputSchema *schemaNode
	Annotations struct{ ReadOnlyHint bool }
}

func (c mcpClient) request(ctx context.Context, method, name string, arguments map[string]any, dst any) error {
	const prefix = "io.modelcontextprotocol/"
	const protocol = "2026-07-28"
	params := map[string]any{"_meta": map[string]any{
		prefix + "protocolVersion":    protocol,
		prefix + "clientInfo":         map[string]string{"name": "olist-sandbox", "version": "1"},
		prefix + "clientCapabilities": map[string]any{},
	}}
	if name != "" {
		params["name"], params["arguments"] = name, arguments
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return errors.New("cannot encode the MCP request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:8080/mcp", bytes.NewReader(body))
	if err != nil {
		return errors.New("cannot build the MCP request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", protocol)
	req.Header.Set("Mcp-Method", method)
	if name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	response, err := c.client.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return errors.New("sandbox check deadline expired")
		case errors.Is(err, context.DeadlineExceeded):
			return errors.New("MCP request timed out")
		default:
			return errors.New("MCP transport failed")
		}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("MCP returned HTTP %d", response.StatusCode)
	}
	var envelope struct {
		Result json.RawMessage
		Error  *struct{ Code int }
	}
	if json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&envelope) != nil {
		return errors.New("invalid MCP response")
	}
	if envelope.Error != nil {
		return fmt.Errorf("MCP returned JSON-RPC error %d", envelope.Error.Code)
	}
	if json.Unmarshal(envelope.Result, dst) != nil {
		return errors.New("invalid MCP result")
	}
	return nil
}

func localHTTP() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		Timeout:       70 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
