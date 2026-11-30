package main

import (
	"context"
	"encoding/json"
	"errors"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

const readDocumentTool = "read_document"

func (c *checker) checkDocument(ctx context.Context, document catalog.Document, listed sandboxTool) error {
	if listed.InputSchema == nil || !listed.Annotations.ReadOnlyHint {
		return errors.New("document tool is absent from read-only discovery")
	}
	op, _ := catalog.ByID(document.OperationID)
	_, path := c.writeTarget(ctx, op)
	args := map[string]any{
		"kind": document.Kind, "account": c.account,
		"owner_id": pathParameterID(op.Path, path, op.PathParams[len(op.PathParams)-1].Name),
	}
	if len(op.PathParams) > 1 {
		args["group_id"] = pathParameterID(op.Path, path, op.PathParams[0].Name)
	}
	before, err := c.upstreamCalls(ctx, op.ID)
	if err != nil {
		return err
	}
	var res sdk.CallToolResult
	if err := c.mcp.request(ctx, "tools/call", readDocumentTool, args, &res); err != nil {
		return err
	}
	if res.IsError || len(res.Content) != 1 {
		return errors.New("could not fetch the seeded document")
	}
	if document.Binary() {
		resource, ok := res.Content[0].(*sdk.EmbeddedResource)
		if !ok || resource.Resource == nil || resource.Resource.MIMEType != "application/pdf" || len(resource.Resource.Blob) == 0 {
			return errors.New("expected the fictional invoice PDF")
		}
	} else {
		text, ok := res.Content[0].(*sdk.TextContent)
		var fields map[string]json.RawMessage
		if !ok || json.Unmarshal([]byte(text.Text), &fields) != nil || len(fields) <= 1 {
			return errors.New("expected the fictional document fields")
		}
	}
	after, err := c.upstreamCalls(ctx, op.ID)
	if err == nil && (after.Attempts != before.Attempts+1 || after.Succeeded != before.Succeeded+1) {
		return errors.New("expected one successful upstream document fetch")
	}
	return err
}
