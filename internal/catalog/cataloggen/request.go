package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// requestSchema builds the JSON Schema for an MCP body and collects the
// components reachable from it. Keep references so recursive schemas work.
func requestSchema(raw json.RawMessage, components map[string]json.RawMessage) (string, error) {
	defs := map[string]any{}
	var convert func(json.RawMessage) (map[string]any, error)
	convert = func(raw json.RawMessage) (map[string]any, error) {
		var node map[string]json.RawMessage
		if err := json.Unmarshal(raw, &node); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(node))
		for key, value := range node {
			switch key {
			case "$ref":
				var ref string
				if err := json.Unmarshal(value, &ref); err != nil {
					return nil, err
				}
				name, ok := strings.CutPrefix(ref, "#/components/schemas/")
				component := components[name]
				if !ok || component == nil {
					return nil, fmt.Errorf("unresolved request schema reference %q", ref)
				}
				if _, seen := defs[name]; !seen {
					defs[name] = nil
					definition, err := convert(component)
					if err != nil {
						return nil, err
					}
					defs[name] = definition
				}
				out[key] = "#/$defs/" + name
			case "properties":
				var properties map[string]json.RawMessage
				if err := json.Unmarshal(value, &properties); err != nil {
					return nil, err
				}
				converted := make(map[string]any, len(properties))
				for name, property := range properties {
					child, err := convert(property)
					if err != nil {
						return nil, fmt.Errorf("%s: %w", name, err)
					}
					converted[name] = child
				}
				out[key] = converted
			case "items", "additionalProperties", "not":
				if len(value) > 0 && value[0] == '{' {
					child, err := convert(value)
					if err != nil {
						return nil, err
					}
					out[key] = child
				} else {
					out[key] = value
				}
			case "allOf", "anyOf", "oneOf":
				var branches []json.RawMessage
				if err := json.Unmarshal(value, &branches); err != nil {
					return nil, err
				}
				converted := make([]map[string]any, len(branches))
				for i, branch := range branches {
					child, err := convert(branch)
					if err != nil {
						return nil, err
					}
					converted[i] = child
				}
				out[key] = converted
			case "nullable":
			case "example":
				out["examples"] = []json.RawMessage{value}
			default:
				out[key] = value
			}
		}
		if bytes.Equal(node["nullable"], []byte("true")) && node["type"] != nil {
			out["type"] = []json.RawMessage{node["type"], json.RawMessage(`"null"`)}
		}
		return out, nil
	}
	body, err := convert(raw)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(struct {
		Body map[string]any `json:"properties"`
		Defs map[string]any `json:"$defs,omitempty"`
	}{Body: map[string]any{"body": body}, Defs: defs})
	return string(encoded), err
}

func writeRequest(raw json.RawMessage, components map[string]json.RawMessage) (media, schema string, required bool, err error) {
	var operation struct {
		Body *struct {
			Required bool `json:"required"`
			Content  map[string]struct {
				Schema json.RawMessage `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
	}
	if err = json.Unmarshal(raw, &operation); err != nil || operation.Body == nil {
		return
	}
	if len(operation.Body.Content) != 1 {
		err = fmt.Errorf("write request must declare exactly one media type")
		return
	}
	for contentType, entry := range operation.Body.Content {
		if contentType != "application/json" && contentType != "multipart/form-data" {
			err = fmt.Errorf("unsupported write request media type %q", contentType)
			return
		}
		media, required = contentType, operation.Body.Required
		schema, err = requestSchema(entry.Schema, components)
	}
	return
}
