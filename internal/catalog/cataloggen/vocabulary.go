package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/labels"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func runVocabulary(specPath, outPath, reviewPath, docsPath string, check, list bool) error {
	review, err := os.ReadFile(reviewPath)
	if err != nil {
		return err
	}
	items, hash := vocabulary.Inventory(), vocabulary.SpecSHA256
	if specPath != "" {
		_, doc, rawHash, err := loadDocument(specPath)
		if err != nil {
			return err
		}
		hash = rawHash
		items, err = vocabularyItems(doc, string(review))
		if err != nil {
			return err
		}
	}
	if err := checkSpecHash("vocabulary", hash, docsPath); err != nil {
		return err
	}
	if hash != labels.SpecSHA256 {
		return fmt.Errorf("vocabulary spec hash %s != label spec hash %s", hash, labels.SpecSHA256)
	}
	if err := checkOperationInventory(items); err != nil {
		return err
	}
	_, missing, err := vocabulary.ReviewInventory(items, string(review))
	if err != nil {
		return err
	}
	if list || check {
		if err := reportMissing(missing, reviewPath, list); err != nil {
			return err
		}
	}
	if specPath == "" || list {
		return nil
	}
	src, err := renderVocabulary(hash, items)
	if err != nil {
		return err
	}
	if check {
		return checkFileMatch(outPath, src)
	}
	return os.WriteFile(outPath, src, 0o644)
}

func reportMissing(missing []vocabulary.Key, reviewPath string, list bool) error {
	labelRows, err := labels.ReviewCoverage()
	if err != nil {
		return err
	}
	labelSet := make(map[string]bool)
	for _, label := range labelRows {
		labelSet[label] = true
	}
	missingCodes, err := labels.ReviewCodeCoverage()
	if err != nil {
		return err
	}
	count := 0
	for _, node := range missingCodes {
		for _, code := range node.UnlabeledCodes {
			fmt.Printf("internal/labels/overrides.json\t%s\t%q\n", node.Location, code)
			count++
		}
	}
	for _, k := range missing {
		if k.Kind == vocabulary.LabelReview {
			labelSet[k.Olist] = true
			continue
		}
		fmt.Printf("%s\t%s\n", reviewPath, vocabulary.ReviewRow(k, "-"))
		count++
	}
	for _, label := range slices.Sorted(maps.Keys(labelSet)) {
		fmt.Printf("internal/labels/translations.tsv\t%q\t-\n", label)
		count++
	}
	if count > 0 && !list {
		return fmt.Errorf("%d translations need review; run scripts/labels --list-missing", count)
	}
	return nil
}

func checkOperationInventory(items []vocabulary.Item) error {
	keys := make(map[vocabulary.Key]bool, len(items))
	for _, item := range items {
		keys[item.Key] = true
	}
	check := func(kind vocabulary.Kind, scope, name string) error {
		key := vocabulary.Key{Kind: kind, Scope: scope, Olist: name}
		if !keys[key] {
			return fmt.Errorf("vocabulary inventory missing %s", key)
		}
		return nil
	}
	for _, op := range catalog.Operations() {
		if err := check(vocabulary.Path, "", op.Path); err != nil {
			return err
		}
		if err := check(vocabulary.Operation, "", op.ID); err != nil {
			return err
		}
		if op.Tag != "" {
			if err := check(vocabulary.Module, "", op.Tag); err != nil {
				return err
			}
		}
		for _, p := range op.Query {
			if err := check(vocabulary.Query, op.ID, p.Name); err != nil {
				return err
			}
		}
		for _, p := range op.PathParams {
			if err := check(vocabulary.PathParameter, op.Path, p.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func vocabularyItems(doc document, review string) ([]vocabulary.Item, error) {
	items := inventoryBuilder{doc: doc, items: make(map[vocabulary.Key]vocabulary.Item)}
	names, _, err := vocabulary.ParseReview(review)
	if err != nil {
		return nil, err
	}
	for key := range names {
		if key.Kind == vocabulary.Table || key.Kind == vocabulary.Relation || key.Kind == vocabulary.Filter || (key.Scope == "gateway" && (key.Kind == vocabulary.Field || key.Kind == vocabulary.Query)) {
			items.items[key] = vocabulary.Item{Key: key}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Components.Schemas)) {
		if err := items.schema(doc.Components.Schemas[name], pointer("#/components/schemas", name), labels.CodeScope{Schema: name}, nil, nil, ""); err != nil {
			return nil, err
		}
	}
	for name, p := range doc.Components.Parameters {
		if err := items.schema(p.Schema, pointer("#/components/parameters", name)+"/schema", labels.CodeScope{Field: p.Name}, nil, p.EnumDescriptions, p.Description); err != nil {
			return nil, err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		if err := items.path(path, doc.Paths[path]); err != nil {
			return nil, err
		}
	}
	return slices.SortedFunc(maps.Values(items.items), func(a, b vocabulary.Item) int {
		return vocabulary.CompareKeys(a.Key, b.Key)
	}), nil
}

type inventoryBuilder struct {
	doc   document
	items map[vocabulary.Key]vocabulary.Item
}

func (b inventoryBuilder) add(kind vocabulary.Kind, scope, name string) {
	key := vocabulary.Key{Kind: kind, Scope: scope, Olist: name}
	b.items[key] = vocabulary.Item{Key: key}
}

func (b inventoryBuilder) path(path string, entry map[string]json.RawMessage) error {
	resource := resourceOfPath(path)
	if resource == "" || !strings.HasPrefix(path, "/") {
		return fmt.Errorf("invalid OpenAPI path %q", path)
	}
	resourceKey := vocabulary.Key{Kind: vocabulary.Resource, Olist: resource}
	if _, ok := b.items[resourceKey]; !ok {
		b.items[resourceKey] = vocabulary.Item{Key: resourceKey}
	}
	key := vocabulary.Key{Kind: vocabulary.Path, Olist: path}
	b.items[key] = vocabulary.Item{Key: key, PathResource: resource}
	var prefix []string
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") && len(segment) > 2 && len(prefix) != 0 {
			b.add(vocabulary.PathParameter, path, segment[1:len(segment)-1])
			collection := vocabulary.Key{Kind: vocabulary.Resource, Olist: strings.Join(prefix, "/")}
			b.items[collection] = vocabulary.Item{Key: collection, Collection: true}
		} else if !literalSegment.MatchString(segment) {
			return fmt.Errorf("invalid OpenAPI path %q", path)
		} else {
			prefix = append(prefix, segment)
		}
	}

	var common []parameter
	if raw := entry["parameters"]; raw != nil {
		if err := json.Unmarshal(raw, &common); err != nil {
			return fmt.Errorf("%s parameters: %w", path, err)
		}
	}
	for _, method := range httpMethods {
		raw := entry[method]
		if raw == nil {
			continue
		}
		var op operation
		if err := json.Unmarshal(raw, &op); err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		if err := b.operation(path, resource, method, op, common); err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return nil
}

func (b inventoryBuilder) operation(path, resource, method string, op operation, common []parameter) error {
	if op.ID == "" {
		return fmt.Errorf("missing operation ID")
	}
	id := vocabulary.Key{Kind: vocabulary.Operation, Olist: op.ID}
	if _, exists := b.items[id]; exists {
		return fmt.Errorf("duplicate operation ID %q", op.ID)
	}
	b.add(id.Kind, id.Scope, id.Olist)
	for _, tag := range op.Tags {
		b.add(vocabulary.Module, "", tag)
	}
	params := make(map[[2]string]parameter)
	for _, input := range append(slices.Clone(common), op.Parameters...) {
		p, err := b.doc.resolveParameter(input)
		if err != nil {
			return err
		}
		params[[2]string{p.In, p.Name}] = p
	}
	for _, p := range params {
		kind, scope := vocabulary.Query, op.ID
		switch p.In {
		case "query":
		case "path":
			kind, scope = vocabulary.PathParameter, path
		default:
			return fmt.Errorf("unsupported %s parameter %q", p.In, p.Name)
		}
		key := vocabulary.Key{Kind: kind, Scope: scope, Olist: p.Name}
		item := vocabulary.Item{Key: key}
		if kind == vocabulary.Query && strings.HasPrefix(p.Name, "data") {
			switch {
			case strings.Contains(p.Name, "Inicial") || strings.HasSuffix(p.Name, "Inicio"):
				item.Suffix = "_from"
			case strings.Contains(p.Name, "Final") || strings.HasSuffix(p.Name, "Fim"):
				item.Suffix = "_to"
			}
		}
		b.items[key] = item
		enumScope := pointer(pointer(string(kind), op.ID), p.Name)
		if err := b.schema(p.Schema, enumScope, labels.CodeScope{Resource: resource, Field: p.Name}, nil, p.EnumDescriptions, p.Description); err != nil {
			return err
		}
	}
	scope := pointer("#/paths", path) + "/" + method
	if op.RequestBody != nil {
		for contentType, mt := range op.RequestBody.Content {
			if mt.Schema != nil {
				if err := b.schema(*mt.Schema, pointer(scope+"/requestBody/content", contentType)+"/schema", labels.CodeScope{}, nil, nil, ""); err != nil {
					return err
				}
			}
		}
	}
	for status, response := range op.Responses {
		for contentType, raw := range response.Content {
			var mt mediaType
			if err := json.Unmarshal(raw, &mt); err != nil {
				return err
			}
			if method == "get" && status == "200" && contentType == "application/json" && len(response.Content) == 1 {
				_, limit := params[[2]string{"query", "limit"}]
				_, offset := params[[2]string{"query", "offset"}]
				if (limit && offset) || isListSchema(mt.Schema) {
					key := vocabulary.Key{Kind: vocabulary.Resource, Olist: resource}
					b.items[key] = vocabulary.Item{Key: key, Collection: true}
				}
			}
			if mt.Schema != nil {
				location := pointer(scope+"/responses/"+status+"/content", contentType) + "/schema"
				if err := b.schema(*mt.Schema, location, labels.CodeScope{}, nil, nil, ""); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (b inventoryBuilder) schema(s schema, scope string, codeScope labels.CodeScope, ancestors []string, parentLabels []string, parentDescription string) error {
	if s.Ref != "" {
		if _, _, err := b.doc.resolveSchema(s.Ref); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
		// A named schema has its own scope, except where allOf merges its fields.
		return nil
	}
	for _, child := range s.AllOf {
		origin, seen := codeScope, ancestors
		if child.Ref != "" {
			name, target, err := b.doc.resolveSchema(child.Ref)
			if err != nil {
				return fmt.Errorf("%s: %w", scope, err)
			}
			if slices.Contains(ancestors, name) {
				return fmt.Errorf("%s: cyclic allOf reference %q", scope, name)
			}
			child, origin = target, labels.CodeScope{Schema: name}
			seen = append(slices.Clone(ancestors), name)
		}
		if err := b.schema(child, scope, origin, seen, parentLabels, parentDescription); err != nil {
			return err
		}
	}
	if len(s.Enum) > 0 {
		r, err := resolveEnum(s, parentLabels, parentDescription)
		if err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
		for _, e := range r.entries {
			key := vocabulary.Key{Kind: vocabulary.Enum, Scope: scope, Olist: e.Code}
			item := vocabulary.Item{Key: key, Label: e.Label}
			if e.Label == "" {
				item.LabelScope = codeScope
			}
			b.items[key] = item
		}
	}
	for name, property := range s.Properties {
		b.add(vocabulary.Field, scope, name)
		child := codeScope
		child.Field = name
		if codeScope.Field != "" {
			child.Field = codeScope.Field + "." + name
		}
		if err := b.schema(property, pointer(scope+"/properties", name), child, ancestors, nil, ""); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := b.schema(*s.Items, scope+"/items", codeScope, ancestors, parentLabels, parentDescription); err != nil {
			return err
		}
	}
	for _, alternatives := range []struct {
		name string
		list []schema
	}{{"oneOf", s.OneOf}, {"anyOf", s.AnyOf}} {
		for index, child := range alternatives.list {
			if err := b.schema(child, fmt.Sprintf("%s/%s/%d", scope, alternatives.name, index), codeScope, ancestors, parentLabels, parentDescription); err != nil {
				return err
			}
		}
	}
	return nil
}

var pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

func pointer(base, name string) string {
	return base + "/" + pointerEscape.Replace(name)
}

func renderVocabulary(hash string, items []vocabulary.Item) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprint(&b, "// Code generated by cataloggen -mode vocabulary. DO NOT EDIT.\npackage vocabulary\n\n")
	if slices.ContainsFunc(items, func(item vocabulary.Item) bool { return item.LabelScope != (labels.CodeScope{}) }) {
		fmt.Fprint(&b, "import \"github.com/Su3h7aM/olist-mcp/internal/labels\"\n\n")
	}
	fmt.Fprintf(&b, "const SpecSHA256 = %q\n\nvar inventory = []Item{\n", hash)
	for _, item := range items {
		fmt.Fprintf(&b, "{Key: Key{Kind:%q, Scope:%q, Olist:%q}", item.Kind, item.Scope, item.Olist)
		if item.Collection {
			fmt.Fprint(&b, ", Collection:true")
		}
		if item.PathResource != "" {
			fmt.Fprintf(&b, ", PathResource:%q", item.PathResource)
		}
		if item.Suffix != "" {
			fmt.Fprintf(&b, ", Suffix:%q", item.Suffix)
		}
		if item.Label != "" {
			fmt.Fprintf(&b, ", Label:%q", item.Label)
		}
		if item.LabelScope != (labels.CodeScope{}) {
			fmt.Fprintf(&b, ", LabelScope:labels.CodeScope{Resource:%q, Schema:%q, Field:%q}", item.LabelScope.Resource, item.LabelScope.Schema, item.LabelScope.Field)
		}
		fmt.Fprintln(&b, "},")
	}
	fmt.Fprintln(&b, "}")
	return format.Source(b.Bytes())
}
