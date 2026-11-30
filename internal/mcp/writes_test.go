package mcp

import (
	"bytes"
	"encoding/json"
	"mime"
	"mime/multipart"
	"slices"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

func TestWriteToolsCoverMirrorOperations(t *testing.T) {
	covered := make(map[string]bool)
	names := make(map[string]bool)
	for _, mutation := range writeTools() {
		op, spec := mutation.op, mutation.spec
		if !op.MirrorWrite() || !op.Scope().Supported() || covered[op.ID] || names[spec.name] {
			t.Fatalf("invalid or duplicate write tool %s for %s", spec.name, op.ID)
		}
		covered[op.ID], names[spec.name] = true, true
		schema := mutation.schema()
		spec.fullSchema = describeWriteSchema(schema)
		credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{"test": {op.Scope(): nil}}}
		full := spec.describeWrite(credential)
		if full == nil {
			t.Fatalf("%s has no described schema for a granted credential", spec.name)
		}
		if compact := compactWriteSchema(schema); !slices.Equal(compact.Required, full.Required) {
			t.Errorf("%s compact required names = %v, want %v", spec.name, compact.Required, full.Required)
		}
		if op.WriteMedia == multipartMedia && len(multipartFields(schema)) == 0 {
			t.Errorf("%s has no multipart fields", op.ID)
		}
		if _, err := schema.Resolve(nil); err != nil {
			t.Errorf("%s has an invalid schema: %v", op.ID, err)
		}
		if (schema.Properties["body"] != nil) != (op.WriteMedia != "") || slices.Contains(schema.Required, "body") != op.BodyRequired {
			t.Errorf("%s has incorrect body schema", op.ID)
		}
		for _, p := range op.PathParams {
			name := pathArgument(op, p.Name)
			if schema.Properties[name] == nil || !slices.Contains(schema.Required, name) {
				t.Errorf("%s lacks path parameter %s", op.ID, name)
			}
		}
	}
	for _, op := range catalog.Operations() {
		mutation := slices.Contains([]string{"POST", "PUT", "PATCH", "DELETE"}, op.Method)
		if covered[op.ID] != mutation {
			t.Errorf("unexpected coverage for %s %s", op.Method, op.Path)
		}
	}
	if len(covered) != 143 {
		t.Errorf("%d write tools, want 143", len(covered))
	}
}

func TestMultipartWriteReplay(t *testing.T) {
	var root jsonschema.Schema
	if err := json.Unmarshal([]byte(`{
		"properties":{"body":{"$ref":"#/$defs/Form"}},
		"$defs":{
			"Form":{"allOf":[{"properties":{"xml":{"allOf":[{"$ref":"#/$defs/File"}]},"numeroPedido":{"type":"integer"}}}]},
			"File":{"oneOf":[{"type":"string","format":"binary"}]}
		}
	}`), &root); err != nil {
		t.Fatal(err)
	}
	fields := multipartFields(&root)
	if !fields["xml"] || fields["numeroPedido"] || root.Defs["File"].OneOf[0].ContentEncoding != "base64" {
		t.Fatal("multipart schema did not resolve the nested file reference")
	}
	body, media, err := encodeMultipart(json.RawMessage(`{"xml":"PHgvPg==","numeroPedido":9007199254740993}`), fields)
	if err != nil {
		t.Fatal(err)
	}
	replay, replayMedia, err := encodeMultipart(json.RawMessage(`{"numeroPedido":9007199254740993,"xml":"PHgvPg=="}`), fields)
	if err != nil || !bytes.Equal(replay, body) || replayMedia != media {
		t.Fatal("multipart replay changed the upstream bytes")
	}
	_, params, err := mime.ParseMediaType(media)
	if err != nil {
		t.Fatal(err)
	}
	form, err := multipart.NewReader(bytes.NewReader(body), params["boundary"]).ReadForm(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer form.RemoveAll()
	if files := form.File["xml"]; len(files) != 1 || files[0].Size != 4 || !slices.Equal(form.Value["numeroPedido"], []string{"9007199254740993"}) {
		t.Fatalf("unexpected multipart form: %v %v", form.File, form.Value)
	}
}
