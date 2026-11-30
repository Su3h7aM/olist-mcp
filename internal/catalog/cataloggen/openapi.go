package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

type schema struct {
	Ref              string            `json:"$ref"`
	Type             string            `json:"type"`
	Description      string            `json:"description"`
	Enum             []json.RawMessage `json:"enum"`
	EnumDescriptions []string          `json:"x-enumDescriptions"`
	Items            *schema           `json:"items"`
	Properties       map[string]schema `json:"properties"`
	AllOf            []schema          `json:"allOf"`
	OneOf            []schema          `json:"oneOf"`
	AnyOf            []schema          `json:"anyOf"`
}

type parameter struct {
	Ref              string   `json:"$ref"`
	Name             string   `json:"name"`
	Required         bool     `json:"required"`
	In               string   `json:"in"`
	Description      string   `json:"description"`
	Schema           schema   `json:"schema"`
	EnumDescriptions []string `json:"x-enumDescriptions"`
}

type mediaType struct {
	Schema *schema `json:"schema"`
}

type requestBody struct {
	Content map[string]mediaType `json:"content"`
}

type response struct {
	Content map[string]json.RawMessage `json:"content"`
}

type operation struct {
	ID          string              `json:"operationId"`
	Tags        []string            `json:"tags"`
	Summary     string              `json:"summary"`
	Parameters  []parameter         `json:"parameters"`
	RequestBody *requestBody        `json:"requestBody"`
	Responses   map[string]response `json:"responses"`
}

type document struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Parameters map[string]parameter `json:"parameters"`
		Schemas    map[string]schema    `json:"schemas"`
	} `json:"components"`
}

func loadDocument(specPath string) ([]byte, document, string, error) {
	if specPath == "" {
		return nil, document{}, "", errors.New("-spec is required")
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		return nil, document{}, "", err
	}
	doc, hash, err := parseDocument(data)
	if err != nil {
		return nil, document{}, "", err
	}
	return data, doc, hash, nil
}

func parseDocument(data []byte) (document, string, error) {
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return document{}, "", err
	}
	if len(doc.Paths) == 0 {
		return document{}, "", errors.New("no paths")
	}
	return doc, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func formatEnumValue(raw json.RawMessage) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case bool:
		return strconv.FormatBool(x), nil
	default:
		return "", fmt.Errorf("unsupported enum value %s", raw)
	}
}

func inferEnumType(s schema) (string, error) {
	if s.Type != "" || len(s.Enum) == 0 {
		return s.Type, nil
	}
	var value any
	if err := json.Unmarshal(s.Enum[0], &value); err != nil {
		return "", err
	}
	switch value.(type) {
	case string:
		return "string", nil
	case float64:
		return "integer", nil
	case bool:
		return "boolean", nil
	default:
		return "", errors.New("unsupported enum type")
	}
}

var httpMethods = []string{"delete", "get", "head", "options", "patch", "post", "put", "trace"}

func (d document) resolveParameter(p parameter) (parameter, error) {
	if p.Ref == "" {
		return p, nil
	}
	name, ok := strings.CutPrefix(p.Ref, "#/components/parameters/")
	if !ok {
		return parameter{}, fmt.Errorf("unsupported parameter reference %q", p.Ref)
	}
	p, ok = d.Components.Parameters[name]
	if !ok || p.Ref != "" {
		return parameter{}, fmt.Errorf("unresolved parameter reference %q", name)
	}
	return p, nil
}

func (d document) resolveSchema(ref string) (string, schema, error) {
	name, ok := strings.CutPrefix(ref, "#/components/schemas/")
	if !ok {
		return "", schema{}, fmt.Errorf("unsupported schema reference %q", ref)
	}
	target, ok := d.Components.Schemas[name]
	if !ok {
		return "", schema{}, fmt.Errorf("unresolved schema reference %q", ref)
	}
	return name, target, nil
}

func checkSpecHash(name, hash, docsPath string) error {
	if hash == "" || hash != catalog.SpecSHA256 {
		return fmt.Errorf("%s spec hash %q != catalog spec hash %q", name, hash, catalog.SpecSHA256)
	}
	if docsPath == "" {
		return nil
	}
	doc, err := os.ReadFile(docsPath)
	if err != nil {
		return err
	}
	if !strings.Contains(string(doc), "`"+hash+"`") {
		return fmt.Errorf("%s does not record %s spec hash %s", docsPath, name, hash)
	}
	return nil
}

func isListSchema(s *schema) bool {
	if s == nil {
		return false
	}
	_, items := s.Properties["itens"]
	return items || s.Type == "array"
}
