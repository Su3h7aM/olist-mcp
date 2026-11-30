package olistfake

import (
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (c *Contract) itemSchema(op operation) object {
	shape := c.shape(op.response)
	if shape.kind == "array" {
		return shape.items
	}
	if items := shape.properties["itens"]; items != nil {
		return c.shape(items).items
	}
	return nil
}

func (c *Contract) project(schema object, row object) object {
	props := c.shape(schema).properties
	if len(props) == 0 {
		return row
	}
	out := make(object, len(row))
	for name := range props {
		if value, ok := row[name]; ok {
			out[name] = value
		}
	}
	return out
}

func scalarString(value any) string {
	if number, ok := value.(float64); ok {
		return strconv.FormatFloat(number, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// SampleBody creates a minimal fictional body for an operation. A caller can
// supply explicit business fields after creating the fixture dependencies.
func (c *Contract) SampleBody(operationID string, id int64, fields map[string]any) (any, bool) {
	op := c.operations[operationID]
	if op.request == nil {
		return nil, true
	}
	body := c.sample(op.requestBody, id, false, 0)
	shape := c.shape(op.requestBody)
	value, _ := body.(object)
	if items, ok := body.([]any); ok && len(items) > 0 {
		value, _ = items[0].(object)
		shape = c.shape(shape.items)
	}
	if value != nil {
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			if shape.properties[name] == nil {
				continue
			}
			previous, existed := value[name]
			value[name] = fields[name]
			if op.request.Validate(body) != nil {
				if existed {
					value[name] = previous
				} else {
					delete(value, name)
				}
			}
		}
		if op.mediaType == "multipart/form-data" {
			for name, property := range shape.properties {
				if property["format"] == "binary" {
					value[name] = base64.StdEncoding.EncodeToString([]byte("Fictional sandbox file"))
				}
			}
		}
	}
	return body, op.request.Validate(body) == nil
}

func (c *Contract) sample(schema object, id int64, output bool, depth int) any {
	if depth > 12 {
		return nil
	}
	if allowed, ok := schema["enum"].([]any); ok {
		for _, item := range allowed {
			if item != nil {
				return item
			}
		}
	}
	if value := schema["default"]; value != nil && !output {
		return value
	}
	shape := c.shape(schema)
	switch shape.kind {
	case "array":
		return []any{c.sample(shape.items, id, output, depth+1)}
	case "integer", "number":
		// Decode request values as JSON numbers for the contract validator.
		return float64(max(id, 1))
	case "boolean":
		return true
	case "string":
		switch schema["format"] {
		case "date":
			return time.Now().Format(time.DateOnly)
		case "date-time":
			return time.Now().UTC().Format(time.RFC3339)
		case "email":
			return "sandbox@example.invalid"
		case "uri", "url":
			return "https://example.invalid/fixture"
		}
		const text = "Fictional sandbox value"
		if n, ok := schema["minLength"].(float64); ok && n > float64(len(text)) {
			return text + strings.Repeat("x", int(n)-len(text))
		}
		if n, ok := schema["maxLength"].(float64); ok && n >= 0 && int(n) < len(text) {
			return text[:int(n)]
		}
		return text
	default:
		value := object{}
		names := shape.required
		if output {
			names = make([]string, 0, len(shape.properties))
			for name := range shape.properties {
				names = append(names, name)
			}
		}
		for _, name := range names {
			property := shape.properties[name]
			v := c.sample(property, id, output, depth+1)
			if output && (strings.HasPrefix(name, "numero") || name == "id") && c.shape(property).kind == "string" {
				v = strconv.FormatInt(id, 10)
			}
			value[name] = v
		}
		return value
	}
}
