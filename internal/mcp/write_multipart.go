package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"mime/multipart"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

const multipartMedia = "multipart/form-data"

func multipartFields(root *jsonschema.Schema) map[string]bool {
	fields := make(map[string]bool)
	walkMultipartSchema(root, root.Properties["body"], func(schema *jsonschema.Schema) {
		for name, field := range schema.Properties {
			binary := false
			walkMultipartSchema(root, field, func(part *jsonschema.Schema) {
				if part.Format == "binary" {
					part.Format = ""
					part.ContentEncoding = "base64"
					part.Description = "File contents encoded in standard base64."
				}
				binary = binary || part.ContentEncoding == "base64"
			})
			fields[name] = fields[name] || binary
		}
	})
	return fields
}

func walkMultipartSchema(root, start *jsonschema.Schema, visit func(*jsonschema.Schema)) {
	seen := make(map[*jsonschema.Schema]bool)
	var walk func(*jsonschema.Schema)
	walk = func(schema *jsonschema.Schema) {
		if schema == nil || seen[schema] {
			return
		}
		seen[schema] = true
		visit(schema)
		if name, ok := strings.CutPrefix(schema.Ref, "#/$defs/"); ok {
			walk(root.Defs[name])
		}
		for _, part := range slices.Concat(schema.AllOf, schema.AnyOf, schema.OneOf) {
			walk(part)
		}
	}
	walk(start)
}

func encodeMultipart(raw json.RawMessage, fields map[string]bool) ([]byte, string, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, "", err
	}
	var canonical bytes.Buffer
	var decoded = make(map[string][]byte, len(values))
	names := slices.Sorted(maps.Keys(values))
	for _, name := range names {
		value := values[name]
		binary, known := fields[name]
		if !known {
			return nil, "", fmt.Errorf("unknown multipart field %q", name)
		}
		if bytes.Equal(value, []byte("null")) {
			continue
		}
		if binary || value[0] == '"' {
			var text string
			if err := json.Unmarshal(value, &text); err != nil {
				return nil, "", err
			}
			value = []byte(text)
		}
		data := []byte(value)
		if binary {
			var err error
			data, err = base64.StdEncoding.DecodeString(string(value))
			if err != nil {
				return nil, "", err
			}
		}
		decoded[name] = data
		fmt.Fprintf(&canonical, "%q %q\n", name, data)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	// A retry must send byte-identical multipart data to replay the logged result.
	boundary := fmt.Sprintf("%x", sha256.Sum256(canonical.Bytes()))
	if err := writer.SetBoundary(boundary); err != nil {
		return nil, "", err
	}
	for _, name := range names {
		data, present := decoded[name]
		if !present {
			continue
		}
		if fields[name] {
			part, err := writer.CreateFormFile(name, name)
			if err != nil {
				return nil, "", err
			}
			if _, err := part.Write(data); err != nil {
				return nil, "", err
			}
		} else if err := writer.WriteField(name, string(data)); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}
