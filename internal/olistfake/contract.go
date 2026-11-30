// Package olistfake serves the pinned Olist contract from an isolated seed.
package olistfake

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/google/jsonschema-go/jsonschema"
)

type object = map[string]any

type media struct{ Schema object }

type content struct{ Content map[string]media }

type operation struct {
	catalog.Operation
	request     *jsonschema.Resolved
	requestBody object
	mediaType   string
	required    bool
	status      int
	response    object
	paged       bool
	array       bool
}

// Contract contains the sandbox metadata from the same OpenAPI file as catalog.
type Contract struct {
	operations map[string]operation
	schemas    map[string]object
}

// LoadContract reads a local copy of the pinned OpenAPI file.
func LoadContract(path string) (*Contract, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read the sandbox OpenAPI file")
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != catalog.SpecSHA256 {
		return nil, errors.New("sandbox OpenAPI file does not match the catalog pin")
	}
	return parseContract(data)
}

func parseContract(data []byte) (*Contract, error) {
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string
			RequestBody struct {
				content
				Required bool
			}
			Responses map[string]content
		}
		Components struct{ Schemas map[string]object }
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, errors.New("invalid OpenAPI file")
	}
	c := &Contract{operations: make(map[string]operation), schemas: spec.Components.Schemas}
	for _, op := range catalog.Operations() {
		entry := spec.Paths[op.Path][strings.ToLower(op.Method)]
		if entry.OperationID != op.ID {
			return nil, fmt.Errorf("operation missing from OpenAPI: %s", op.ID)
		}
		route := operation{Operation: op, required: entry.RequestBody.Required}
		for _, code := range []int{200, 201, 202, 204} {
			if res, ok := entry.Responses[strconv.Itoa(code)]; ok {
				route.status, route.response = code, res.Content["application/json"].Schema
				break
			}
		}
		if route.status == 0 {
			return nil, fmt.Errorf("success response missing from OpenAPI: %s", op.ID)
		}
		for _, mime := range []string{"application/json", "multipart/form-data"} {
			if req, ok := entry.RequestBody.Content[mime]; ok {
				route.mediaType, route.requestBody = mime, req.Schema
				var err error
				route.request, err = c.validator(req.Schema)
				if err != nil {
					return nil, fmt.Errorf("request schema for %s: %w", op.ID, err)
				}
				break
			}
		}
		if op.Method == http.MethodGet {
			response := c.shape(route.response)
			_, route.paged = response.properties["itens"]
			route.paged = route.paged && response.properties["paginacao"] != nil
			route.paged = route.paged || op.List || op.ID == "ListarOrdemServicoAction"
			route.array = response.kind == "array"
		}
		c.operations[op.ID] = route
	}
	return c, nil
}

const schemaPrefix = "#/components/schemas/"

func (c *Contract) validator(schema object) (*jsonschema.Resolved, error) {
	defs := make(map[string]*jsonschema.Schema)
	var normalize func(*jsonschema.Schema)
	normalize = func(s *jsonschema.Schema) {
		if name, ok := strings.CutPrefix(s.Ref, schemaPrefix); ok {
			s.Ref = "#/$defs/" + name
			if def, exists := c.schemas[name]; exists && defs[name] == nil {
				child, err := decodeSchema(def)
				if err == nil {
					defs[name] = child
					normalize(child)
				}
			}
		}
		for _, child := range s.Properties {
			normalize(child)
		}
		if s.Items != nil {
			normalize(s.Items)
		}
		for _, group := range [][]*jsonschema.Schema{s.AllOf, s.AnyOf, s.OneOf} {
			for _, child := range group {
				normalize(child)
			}
		}
		if s.Extra["nullable"] == true {
			// Olist places nullable beside both typed schemas and allOf refs.
			s.AnyOf = []*jsonschema.Schema{new(*s), {Type: "null"}}
			*s = jsonschema.Schema{AnyOf: s.AnyOf}
		}
	}
	root, err := decodeSchema(schema)
	if err != nil {
		return nil, err
	}
	normalize(root)
	root.Defs = defs
	return root.Resolve(nil)
}

func decodeSchema(value object) (*jsonschema.Schema, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var schema jsonschema.Schema
	return &schema, json.Unmarshal(data, &schema)
}

type shape struct {
	kind       string
	properties map[string]object
	required   []string
	items      object
}

// shape collects fields inherited with allOf without changing their validators.
func (c *Contract) shape(schema object) shape {
	result := shape{properties: make(map[string]object)}
	var visit func(object, int)
	visit = func(s object, depth int) {
		if depth > 24 {
			return
		}
		if ref, ok := s["$ref"].(string); ok {
			visit(c.schemas[strings.TrimPrefix(ref, schemaPrefix)], depth+1)
		}
		for _, key := range []string{"allOf", "oneOf", "anyOf"} {
			if choices, ok := s[key].([]any); ok {
				for _, choice := range choices {
					branch, _ := choice.(object)
					visit(branch, depth+1)
					if key != "allOf" {
						break
					}
				}
			}
		}
		if kind, ok := s["type"].(string); ok {
			result.kind = kind
		}
		if props, ok := s["properties"].(object); ok {
			for name, property := range props {
				result.properties[name], _ = property.(object)
			}
		}
		if required, ok := s["required"].([]any); ok {
			for _, name := range required {
				if s, ok := name.(string); ok && !slices.Contains(result.required, s) {
					result.required = append(result.required, s)
				}
			}
		}
		if items, ok := s["items"].(object); ok {
			result.items = items
		}
	}
	visit(schema, 0)
	return result
}
