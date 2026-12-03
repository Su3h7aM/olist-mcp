package mcp

import (
	"bytes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/query"
)

// A describe document is a JSON Schema object with extra members. The caller
// puts the schema keywords at the top level, not under a member of its own:
// "properties" and "$defs" hold the schemas that pages divide, and each local
// "$ref" is a JSON Pointer from the document root. Other top-level members are
// metadata. Only "omitted_relations" is divided among pages.

var (
	pointerEscaper   = strings.NewReplacer("~", "~0", "/", "~1")
	pointerUnescaper = strings.NewReplacer("~1", "/", "~0", "~")
)

func pointerTo(tokens ...string) string {
	var pointer strings.Builder
	for _, token := range tokens {
		pointer.WriteByte('/')
		pointer.WriteString(pointerEscaper.Replace(token))
	}
	return pointer.String()
}

func pointerTokens(pointer string) []string {
	if pointer == "" {
		return nil
	}
	tokens := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i, token := range tokens {
		tokens[i] = pointerUnescaper.Replace(token)
	}
	return tokens
}

// pointerWithin reports whether pointer is base or one of its descendants.
func pointerWithin(pointer, base string) bool {
	rest, ok := strings.CutPrefix(pointer, base)
	return ok && (rest == "" || rest[0] == '/')
}

func lookupPointer(value any, pointer string) (any, bool) {
	for _, token := range pointerTokens(pointer) {
		switch node := value.(type) {
		case map[string]any:
			child, ok := node[token]
			if !ok {
				return nil, false
			}
			value = child
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) {
				return nil, false
			}
			value = node[index]
		default:
			return nil, false
		}
	}
	return value, true
}

// decodeExact keeps the spelling of numbers, so a document encodes to the same bytes again.
func decodeExact(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(value)
}

// describeDocument returns a private generic copy of a describe response.
func describeDocument(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var document map[string]any
	if err := decodeExact(data, &document); err != nil {
		return nil, err
	}
	if document == nil {
		return nil, errors.New("describe document is not an object")
	}
	return document, nil
}

// eachSubschema visits the direct object subschemas of node in a stable order.
// The pointer is relative to node. replace stores another schema at that place.
func eachSubschema(node map[string]any, visit func(pointer string, child map[string]any, replace func(map[string]any))) {
	for _, keyword := range slices.Sorted(maps.Keys(node)) {
		switch keyword {
		case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
			children, _ := node[keyword].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(children)) {
				if child, ok := children[name].(map[string]any); ok {
					visit(pointerTo(keyword, name), child, func(schema map[string]any) { children[name] = schema })
				}
			}
		case "allOf", "anyOf", "oneOf", "prefixItems":
			children, _ := node[keyword].([]any)
			for index, value := range children {
				if child, ok := value.(map[string]any); ok {
					visit(pointerTo(keyword, strconv.Itoa(index)), child, func(schema map[string]any) { children[index] = schema })
				}
			}
		case "items", "additionalItems", "unevaluatedItems", "contains", "additionalProperties", "unevaluatedProperties",
			"propertyNames", "not", "if", "then", "else", "contentSchema":
			if child, ok := node[keyword].(map[string]any); ok {
				visit(pointerTo(keyword), child, func(schema map[string]any) { node[keyword] = schema })
			}
		}
	}
}

func localRef(node map[string]any) (string, bool) {
	ref, _ := node["$ref"].(string)
	return strings.CutPrefix(ref, "#")
}

// eachRef visits the target of each local reference in node and its subschemas.
func eachRef(node map[string]any, visit func(target string)) {
	if target, ok := localRef(node); ok {
		visit(target)
	}
	eachSubschema(node, func(_ string, child map[string]any, _ func(map[string]any)) { eachRef(child, visit) })
}

// refClosure returns, in order, every target that the references in node reach.
func refClosure(document, node map[string]any) ([]string, error) {
	seen := make(map[string]bool)
	var failure error
	queue := []map[string]any{node}
	for next := 0; next < len(queue); next++ {
		eachRef(queue[next], func(target string) {
			if seen[target] {
				return
			}
			seen[target] = true
			value, ok := lookupPointer(document, target)
			if !ok {
				failure = fmt.Errorf("unresolved schema reference #%s", target)
				return
			}
			if schema, ok := value.(map[string]any); ok {
				queue = append(queue, schema)
			}
		})
	}
	return slices.Sorted(maps.Keys(seen)), failure
}

func schemaShape(schema any) (string, error) {
	data, err := json.Marshal(schema)
	return string(data), err
}

func definitionRef(name string) map[string]any {
	return map[string]any{"$ref": "#" + pointerTo("$defs", name)}
}

// A reference alone is already shared. Replacing it could also create a loop.
func bareRef(schema map[string]any) bool {
	_, ok := schema["$ref"]
	return ok && len(schema) == 1
}

// deduper holds the state of one dedupeSchema call.
type deduper struct {
	defs    map[string]any
	targets []string          // targets of the references in the source
	names   map[string]string // definition name by shape
	counts  map[string]int    // occurrences by shape
	number  int               // last number of a new definition name
	err     error
}

// pinned reports whether a subschema must stay in place, because a reference
// points to one of its descendants.
func (d *deduper) pinned(pointer string) bool {
	return slices.ContainsFunc(d.targets, func(target string) bool { return target != pointer && pointerWithin(target, pointer) })
}

func (d *deduper) shape(schema any) string {
	shape, err := schemaShape(schema)
	if err != nil {
		d.err = err
	}
	return shape
}

// alias turns each repeated definition into a reference to the first one. It
// keeps each name, because references can use it.
func (d *deduper) alias() {
	for _, name := range slices.Sorted(maps.Keys(d.defs)) {
		schema, ok := d.defs[name].(map[string]any)
		if !ok || bareRef(schema) {
			continue
		}
		shape := d.shape(schema)
		canonical, repeated := d.names[shape]
		if !repeated {
			d.names[shape], d.counts[shape] = name, 1
			continue
		}
		reference := definitionRef(canonical)
		if len(d.shape(reference)) < len(shape) && !d.pinned(pointerTo("$defs", name)) {
			d.defs[name] = reference
		}
	}
}

// count looks inside each shape only once, so that the parts of a repeated
// subschema do not count as repeated themselves.
func (d *deduper) count(node map[string]any) {
	eachSubschema(node, func(_ string, child map[string]any, _ func(map[string]any)) {
		shape := d.shape(child)
		if d.counts[shape]++; d.counts[shape] == 1 {
			d.count(child)
		}
	})
}

// share replaces the repeated subschemas of node with references, where that
// makes the document smaller. base is the pointer of node.
func (d *deduper) share(base string, node map[string]any) {
	eachSubschema(node, func(relative string, child map[string]any, replace func(map[string]any)) {
		pointer, shape := base+relative, d.shape(child)
		name, defined := d.names[shape]
		number := d.number
		if !defined {
			for taken := true; taken; _, taken = d.defs[name] {
				number++
				name = "shared_" + strconv.Itoa(number)
			}
		}
		reference := definitionRef(name)
		before, after := len(shape), len(d.shape(reference))
		if !defined {
			// A new definition also stores the shape once, with its name.
			before, after = d.counts[shape]*before, d.counts[shape]*after+len(shape)+len(name)+len(`"":,`)
		}
		if d.counts[shape] < 2 || bareRef(child) || after >= before || d.pinned(pointer) {
			d.share(pointer, child)
			return
		}
		replace(reference)
		if !defined {
			d.number, d.names[shape], d.defs[name] = number, name, child
			d.share(pointerTo("$defs", name), child)
		}
	})
}

// dedupeSchema moves repeated definitions and subschemas of a describe document
// into one definition each, in place. Every existing reference keeps its target.
func dedupeSchema(document map[string]any) error {
	d := &deduper{names: make(map[string]string), counts: make(map[string]int)}
	eachRef(document, func(target string) { d.targets = append(d.targets, target) })
	if d.defs, _ = document["$defs"].(map[string]any); d.defs == nil {
		d.defs = make(map[string]any)
	}
	d.alias()

	root := maps.Clone(document)
	delete(root, "$defs")
	sources := []map[string]any{root}
	pointers := []string{""}
	for _, name := range slices.Sorted(maps.Keys(d.defs)) {
		if schema, ok := d.defs[name].(map[string]any); ok {
			sources, pointers = append(sources, schema), append(pointers, pointerTo("$defs", name))
		}
	}
	for _, source := range sources {
		d.count(source)
	}
	for i, source := range sources {
		d.share(pointers[i], source)
	}
	maps.Copy(document, root)
	if len(d.defs) != 0 {
		document["$defs"] = d.defs
	}
	return d.err
}

const (
	maxPropertyDepth   = 16
	maxPropertyChoices = 40
)

// propertyLevel collects the declarations of one segment of a property path.
type propertyLevel struct {
	fixed, variants []any // declarations that always apply, and declarations of alternatives
	arrays          int   // arrays between the parent and the object that declares the property
	available       map[string]bool
}

// findProperty looks for name through references, combinators and array items.
func findProperty(document map[string]any, parents []map[string]any, name string) propertyLevel {
	level := propertyLevel{available: make(map[string]bool)}
	type visited struct {
		target      string
		alternative bool
	}
	seen := make(map[visited]bool)
	var visit func(node map[string]any, alternative bool, arrays int)
	visit = func(node map[string]any, alternative bool, arrays int) {
		properties, _ := node["properties"].(map[string]any)
		for key := range properties {
			level.available[key] = true
		}
		if schema, ok := properties[name]; ok {
			if len(level.fixed)+len(level.variants) == 0 {
				level.arrays = arrays
			}
			if alternative {
				level.variants = append(level.variants, schema)
			} else {
				level.fixed = append(level.fixed, schema)
			}
		}
		if target, ok := localRef(node); ok && !seen[visited{target, alternative}] {
			seen[visited{target, alternative}] = true
			if value, ok := lookupPointer(document, target); ok {
				if schema, ok := value.(map[string]any); ok {
					visit(schema, alternative, arrays)
				}
			}
		}
		for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
			branches, _ := node[keyword].([]any)
			for _, branch := range branches {
				if schema, ok := branch.(map[string]any); ok {
					visit(schema, alternative || keyword != "allOf" && len(branches) > 1, arrays)
				}
			}
		}
		if items, ok := node["items"].(map[string]any); ok {
			visit(items, alternative, arrays+1)
		}
	}
	for _, parent := range parents {
		visit(parent, false, 0)
	}
	return level
}

// requiresProperty reports whether the document requires the last name of path
// wherever the objects before it are present. A requirement of every alternative
// of an anyOf or oneOf holds; a requirement of only some of them does not.
func requiresProperty(document map[string]any, path []string) bool {
	type visited struct {
		target string
		names  int // length of the rest of path
	}
	known := make(map[visited]bool)
	var requires func(schema any, path []string) bool
	requires = func(schema any, path []string) bool {
		node, ok := schema.(map[string]any)
		if !ok {
			return false
		}
		holds := func(branch any) bool { return requires(branch, path) }
		if len(path) == 1 {
			if names, _ := node["required"].([]any); slices.Contains(names, any(path[0])) {
				return true
			}
		} else if properties, _ := node["properties"].(map[string]any); requires(properties[path[0]], path[1:]) {
			return true
		}
		if target, ok := localRef(node); ok {
			key := visited{target, len(path)}
			result, seen := known[key]
			if !seen {
				known[key] = false // A cycle adds no requirement.
				value, _ := lookupPointer(document, target)
				result = holds(value)
				known[key] = result
			}
			if result {
				return true
			}
		}
		if branches, _ := node["allOf"].([]any); slices.ContainsFunc(branches, holds) {
			return true
		}
		for _, keyword := range []string{"anyOf", "oneOf"} {
			branches, _ := node[keyword].([]any)
			if len(branches) != 0 && !slices.ContainsFunc(branches, func(branch any) bool { return !holds(branch) }) {
				return true
			}
		}
		return holds(node["items"])
	}
	return requires(document, path)
}

func uniqueSchemas(schemas []any) ([]any, error) {
	var result []any
	seen := make(map[string]bool)
	for _, schema := range schemas {
		shape, err := schemaShape(schema)
		if err != nil {
			return nil, err
		}
		if !seen[shape] {
			seen[shape] = true
			result = append(result, schema)
		}
	}
	return result, nil
}

// declaration joins all schemas that declare one property.
func (level propertyLevel) declaration() (any, error) {
	parts, err := uniqueSchemas(level.fixed)
	if err != nil {
		return nil, err
	}
	variants, err := uniqueSchemas(level.variants)
	if err != nil {
		return nil, err
	}
	if len(variants) > 1 {
		parts = append(parts, map[string]any{"anyOf": variants})
	} else {
		parts = append(parts, variants...)
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	return map[string]any{"allOf": parts}, nil
}

func unknownProperty(parent []string, available map[string]bool) error {
	names := slices.Sorted(maps.Keys(available))
	where := "At the top level"
	if len(parent) != 0 {
		where = fmt.Sprintf("In %q", strings.Join(parent, "."))
	}
	choices := "there are no properties"
	if len(names) != 0 {
		suffix := ""
		if len(names) > maxPropertyChoices {
			names, suffix = names[:maxPropertyChoices], ", ..."
		}
		choices = "use one of: " + strings.Join(names, ", ") + suffix
	}
	return query.ReadError{Code: "invalid_arguments", Message: "Unknown property. " + where + " " + choices + "."}
}

// selectProperty returns the describe document of one dotted property path, such
// as "fields" or "body.estoque": the nesting of the argument, its declaration,
// whether each level requires it, and everything that its references need. A
// referenced root property is complete, so that array pointers stay valid.
func selectProperty(document map[string]any, path string) (map[string]any, error) {
	segments := strings.SplitN(path, ".", maxPropertyDepth+1)
	if len(segments) > maxPropertyDepth {
		return nil, query.ReadError{Code: "invalid_arguments", Message: fmt.Sprintf("A property path has at most %d names.", maxPropertyDepth)}
	}
	parents := []map[string]any{document}
	levels := make([]propertyLevel, len(segments))
	for i, segment := range segments {
		levels[i] = findProperty(document, parents, segment)
		if len(levels[i].fixed)+len(levels[i].variants) == 0 {
			return nil, unknownProperty(segments[:i], levels[i].available)
		}
		// Equal parents would multiply the declarations at each later level.
		found, err := uniqueSchemas(slices.Concat(levels[i].fixed, levels[i].variants))
		if err != nil {
			return nil, err
		}
		parents = nil
		for _, schema := range found {
			if node, ok := schema.(map[string]any); ok {
				parents = append(parents, node)
			}
		}
	}
	selected, err := levels[len(levels)-1].declaration()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	for i := len(segments) - 1; i >= 0; i-- {
		result = map[string]any{"type": "object", "properties": map[string]any{segments[i]: selected}}
		if requiresProperty(document, segments[:i+1]) {
			result["required"] = []any{segments[i]}
		}
		for range levels[i].arrays {
			result = map[string]any{"type": "array", "items": result}
		}
		selected = result
	}

	included := make(map[string]bool)
	var failure error
	queue := []map[string]any{result}
	for next := 0; next < len(queue); next++ {
		eachRef(queue[next], func(target string) {
			tokens := pointerTokens(target)
			if len(tokens) < 2 || tokens[0] != "properties" && tokens[0] != "$defs" {
				failure = fmt.Errorf("unsupported schema reference #%s", target)
				return
			}
			container, name := tokens[0], tokens[1]
			member := pointerTo(container, name)
			if included[member] {
				return
			}
			included[member] = true
			value, ok := lookupPointer(document, member)
			if !ok {
				failure = fmt.Errorf("unresolved schema reference #%s", target)
				return
			}
			members, _ := result[container].(map[string]any)
			if members == nil {
				members = make(map[string]any)
				result[container] = members
			}
			members[name] = value
			if schema, ok := value.(map[string]any); ok {
				queue = append(queue, schema)
			}
		})
	}
	if failure != nil {
		return nil, failure
	}
	// The result shares schemas with the source. A copy makes each place independent.
	return describeDocument(result)
}

const (
	// The purpose keeps describe tokens apart from other data of the same cipher.
	describePagePurpose  = "describe-page/v1"
	describeTokenVersion = 1
	maxDescribeToken     = 512
	maxDescribePages     = 999999

	fragmentMode = "fragments"
	chunkMode    = "chunks"

	omittedMember = "omitted_relations"
)

var (
	invalidPage = query.ReadError{Code: "invalid_page", Message: "The page token does not belong to these arguments. Call describe again without page."}
	stalePage   = query.ReadError{Code: "stale_page", Message: "The description or the grants changed. Call describe again without page."}
	// errPageOverflow marks content that fragments cannot divide below the wire bound.
	errPageOverflow = errors.New("describe content exceeds one page")
)

type describeSelector struct {
	Kind string `json:"kind"` // entity, action or document
	Name string `json:"name"`
}

// describeCall holds the values of one describe request that a page token binds.
type describeCall struct {
	Credential          string
	Selector            describeSelector
	Relations, Accounts []string // Accounts is the effective account set
	Property, Page      string
	Grants              [sha256.Size]byte // effective grants and fixed filters of Accounts
}

func (c describeCall) additionalData() ([]byte, error) {
	set := func(values []string) []string { return slices.Compact(slices.Sorted(slices.Values(values))) }
	return json.Marshal([]any{describePagePurpose, c.Credential, c.Selector, set(c.Relations), set(c.Accounts), c.Property})
}

type describeToken struct {
	Version   int    `json:"v"`
	Mode      string `json:"mode"`
	Index     int    `json:"index"`
	GrantHash string `json:"grant_hash"`
	Digest    string `json:"digest"`
}

// describePager answers describe calls in replies of at most wireBytes, without
// server state. The cipher must be an AEAD that generates its own nonces.
type describePager struct {
	cipher    cipher.AEAD
	wireBytes int
}

func (p describePager) seal(token describeToken, additional []byte) (string, error) {
	body, err := json.Marshal(token)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(p.cipher.Seal(nil, nil, body, additional)), nil
}

func (p describePager) open(value string, additional []byte) (describeToken, error) {
	var token describeToken
	if len(value) > maxDescribeToken {
		return token, invalidPage
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return token, invalidPage
	}
	body, err := p.cipher.Open(nil, nil, data, additional)
	if err != nil || json.Unmarshal(body, &token) != nil || token.Version != describeTokenVersion {
		return describeToken{}, invalidPage
	}
	return token, nil
}

type describeHeader struct {
	Mode        string  `json:"mode"`
	PageIndex   int     `json:"page_index"`
	TotalPages  int     `json:"total_pages"`
	NextPage    *string `json:"next_page"`
	Instruction string  `json:"instruction"`
}

// newDescribeHeader builds the navigation of one page. next is empty on the last page.
func newDescribeHeader(mode string, index, total int, next string) describeHeader {
	header := describeHeader{Mode: mode, PageIndex: index, TotalPages: total}
	if next != "" {
		header.NextPage = &next
	}
	switch {
	case mode == chunkMode:
		header.Instruction = fmt.Sprintf("Chunked response (page %d/%d). Concatenate chunk strings in page_index order, verify sha256(utf8) == schema_digest, then parse JSON.", index, total)
	case next != "":
		header.Instruction = fmt.Sprintf(`Partial response (page %d/%d). Call describe again with page="%s" until next_page is null, or pass property="<name>" for one section.`, index, total, next)
	default:
		header.Instruction = fmt.Sprintf(`Partial response (page %d/%d). This is the last page. Pass property="<name>" for one section.`, index, total)
	}
	return header
}

type describeFragment struct {
	Pointer string `json:"pointer"`
	Value   any    `json:"value"`
}

type fragmentPage struct {
	describeHeader
	Metadata   map[string]any     `json:"metadata,omitempty"`
	Fragments  []describeFragment `json:"fragments"`
	SharedDeps []describeFragment `json:"shared_deps,omitempty"`
	Omitted    []any              `json:"omitted_relations,omitempty"`
}

type chunkPage struct {
	describeHeader
	SchemaDigest string `json:"schema_digest"`
	Chunk        string `json:"chunk"`
}

type describePage interface{ setHeader(describeHeader) }

func (h *describeHeader) setHeader(value describeHeader) { *h = value }

func (p describePager) fits(page any) (bool, error) {
	_, size, err := encodeResult(page, false)
	return size <= p.wireBytes, err
}

// reply answers one describe call with the complete response, or with one page
// of it. The response is rebuilt on each call, so a page needs no stored state.
// A request that the caller can correct fails with a query.ReadError.
func (p describePager) reply(response any, call describeCall) (*sdk.CallToolResult, error) {
	additional, err := call.additionalData()
	if err != nil {
		return nil, err
	}
	grants := hex.EncodeToString(call.Grants[:])
	var token describeToken
	if call.Page != "" {
		if token, err = p.open(call.Page, additional); err != nil {
			return nil, err
		}
		if token.GrantHash != grants {
			return nil, stalePage
		}
	}
	document, err := describeDocument(response)
	if err != nil {
		return nil, err
	}
	if call.Property != "" {
		if document, err = selectProperty(document, call.Property); err != nil {
			return nil, err
		}
	}
	if err := dedupeSchema(document); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	if call.Page != "" && token.Digest != digest {
		return nil, stalePage
	}
	whole, size, err := encodeResult(json.RawMessage(canonical), false)
	if err != nil {
		return nil, err
	}
	if size <= p.wireBytes {
		if call.Page != "" {
			return nil, invalidPage
		}
		return whole, nil
	}

	next := describeToken{Version: describeTokenVersion, Mode: fragmentMode, Index: maxDescribePages, GrantHash: grants, Digest: digest}
	longest, err := p.seal(next, additional)
	if err != nil {
		return nil, err
	}
	// Pages are measured with the longest possible navigation.
	reserve := func(mode string) describeHeader {
		return newDescribeHeader(mode, maxDescribePages, maxDescribePages, strings.Repeat("A", len(longest)))
	}
	pages, err := p.fragmentPages(document, reserve(fragmentMode))
	if errors.Is(err, errPageOverflow) {
		next.Mode = chunkMode
		pages, err = p.chunkPages(string(canonical), digest, reserve(chunkMode))
	}
	if err != nil {
		return nil, err
	}
	index := 1
	if call.Page != "" {
		if index = token.Index; token.Mode != next.Mode || index < 2 || index > len(pages) {
			return nil, invalidPage
		}
	}
	following := ""
	if index < len(pages) {
		next.Index = index + 1
		if following, err = p.seal(next, additional); err != nil {
			return nil, err
		}
	}
	page := pages[index-1]
	page.setHeader(newDescribeHeader(next.Mode, index, len(pages), following))
	result, size, err := encodeResult(page, false)
	if err == nil && size > p.wireBytes {
		err = fmt.Errorf("describe page has %d bytes, above the bound of %d", size, p.wireBytes)
	}
	return result, err
}

// pageItem is an indivisible part of a fragment page: one fragment or one omitted relation.
type pageItem struct {
	fragment *describeFragment
	omitted  any
	deps     []string
	shell    bool // the properties of the fragment follow as their own fragments
}

func (item pageItem) covers(pointer string) bool {
	if item.fragment == nil || !pointerWithin(pointer, item.fragment.Pointer) {
		return false
	}
	return !item.shell || pointer != item.fragment.Pointer && !pointerWithin(pointer, item.fragment.Pointer+"/properties")
}

type fragmentSplitter struct {
	pager        describePager
	document     map[string]any
	metadata     map[string]any
	metadataDeps []string
	header       describeHeader
}

// build makes a page of items, with the referenced schemas that it does not already hold.
func (s *fragmentSplitter) build(items []pageItem, first bool) (*fragmentPage, error) {
	page := &fragmentPage{describeHeader: s.header, Fragments: []describeFragment{}}
	needed := make(map[string]bool)
	if first {
		page.Metadata = s.metadata
		for _, pointer := range s.metadataDeps {
			needed[pointer] = true
		}
	}
	for _, item := range items {
		if item.fragment == nil {
			page.Omitted = append(page.Omitted, item.omitted)
			continue
		}
		page.Fragments = append(page.Fragments, *item.fragment)
		for _, pointer := range item.deps {
			needed[pointer] = true
		}
	}
	held := func(pointer string) bool {
		if tokens := pointerTokens(pointer); first && len(tokens) != 0 {
			if _, ok := s.metadata[tokens[0]]; ok {
				return true
			}
		}
		if slices.ContainsFunc(items, func(item pageItem) bool { return item.covers(pointer) }) {
			return true
		}
		for other := range needed {
			if other != pointer && pointerWithin(pointer, other) {
				return true
			}
		}
		return false
	}
	for _, pointer := range slices.Sorted(maps.Keys(needed)) {
		if held(pointer) {
			continue
		}
		value, ok := lookupPointer(s.document, pointer)
		if !ok {
			return nil, fmt.Errorf("unresolved schema reference #%s", pointer)
		}
		page.SharedDeps = append(page.SharedDeps, describeFragment{pointer, value})
	}
	return page, nil
}

func (s *fragmentSplitter) fits(items []pageItem, first bool) (*fragmentPage, bool, error) {
	page, err := s.build(items, first)
	if err != nil {
		return nil, false, err
	}
	ok, err := s.pager.fits(page)
	return page, ok, err
}

// items returns the schema at pointer as one fragment. A schema that exceeds a
// page is divided into its shell and its properties.
func (s *fragmentSplitter) items(pointer string, value any, shell bool) ([]pageItem, error) {
	item := pageItem{fragment: &describeFragment{pointer, value}, shell: shell}
	schema, isSchema := value.(map[string]any)
	if isSchema {
		var err error
		if item.deps, err = refClosure(s.document, schema); err != nil {
			return nil, err
		}
	}
	if _, ok, err := s.fits([]pageItem{item}, false); err != nil || ok {
		return []pageItem{item}, err
	}
	properties, _ := schema["properties"].(map[string]any)
	if shell || len(properties) == 0 {
		return nil, errPageOverflow
	}
	outer := maps.Clone(schema)
	outer["properties"] = map[string]any{}
	result, err := s.items(pointer, outer, true)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		inner, err := s.items(pointer+pointerTo("properties", name), properties[name], false)
		if err != nil {
			return nil, err
		}
		result = append(result, inner...)
	}
	return result, nil
}

// fragmentPages divides a document by its root properties and definitions.
// Page 1 holds the metadata. Each page holds the targets of its references.
func (p describePager) fragmentPages(document map[string]any, header describeHeader) ([]describePage, error) {
	s := &fragmentSplitter{pager: p, document: document, metadata: maps.Clone(document), header: header}
	var items []pageItem
	if omitted, _ := document[omittedMember].([]any); len(omitted) != 0 {
		delete(s.metadata, omittedMember)
		for _, relation := range omitted {
			items = append(items, pageItem{omitted: relation})
		}
	}
	containers := make(map[string]map[string]any)
	for _, container := range []string{"properties", "$defs"} {
		if members, _ := document[container].(map[string]any); len(members) != 0 {
			delete(s.metadata, container)
			containers[container] = members
		}
	}
	var err error
	if s.metadataDeps, err = refClosure(document, s.metadata); err != nil {
		return nil, err
	}
	// A definition that no earlier part references travels as its own fragment.
	delivered := make(map[string]bool)
	deliver := func(pointers []string) {
		for _, pointer := range pointers {
			delivered[pointer] = true
		}
	}
	deliver(s.metadataDeps)
	for _, container := range []string{"properties", "$defs"} {
		for _, name := range slices.Sorted(maps.Keys(containers[container])) {
			pointer := pointerTo(container, name)
			if container == "$defs" && delivered[pointer] {
				continue
			}
			parts, err := s.items(pointer, containers[container][name], false)
			if err != nil {
				return nil, err
			}
			for _, part := range parts {
				deliver(part.deps)
			}
			items = append(items, parts...)
		}
	}

	var pages []describePage
	current, ok, err := s.fits(nil, true)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errPageOverflow
	}
	var pending []pageItem // the items of the current page
	for _, item := range items {
		page, ok, err := s.fits(append(pending, item), len(pages) == 0)
		if err != nil {
			return nil, err
		}
		if !ok {
			pages = append(pages, current)
			pending = nil
			if page, ok, err = s.fits([]pageItem{item}, false); err != nil {
				return nil, err
			}
			if !ok {
				return nil, errPageOverflow
			}
		}
		pending, current = append(pending, item), page
	}
	return append(pages, current), nil
}

// chunkPages divides the encoded document at code point boundaries. JSON escapes
// each code point on its own, so the reply grows by a fixed cost for each one.
func (p describePager) chunkPages(text, digest string, header describeHeader) ([]describePage, error) {
	page := &chunkPage{describeHeader: header, SchemaDigest: digest}
	size := func(chunk string) (int, error) {
		page.Chunk = chunk
		_, size, err := encodeResult(page, false)
		return size, err
	}
	empty, err := size("")
	if err != nil {
		return nil, err
	}
	costs := make(map[rune]int)
	var pages []describePage
	start, used := 0, empty
	cut := func(end int) {
		pages = append(pages, &chunkPage{header, digest, text[start:end]})
		start, used = end, empty
	}
	for offset, point := range text {
		cost, known := costs[point]
		if !known {
			single, err := size(string(point))
			if err != nil {
				return nil, err
			}
			cost = single - empty
			costs[point] = cost
		}
		if used+cost > p.wireBytes {
			if offset == start {
				return nil, fmt.Errorf("describe wire bound of %d bytes cannot hold a chunk", p.wireBytes)
			}
			cut(offset)
		}
		used += cost
	}
	cut(len(text))
	return pages, nil
}

func setPointer(document map[string]any, pointer string, value any) error {
	tokens := pointerTokens(pointer)
	if len(tokens) == 0 {
		return errors.New("a fragment cannot replace the document")
	}
	node := document
	for _, token := range tokens[:len(tokens)-1] {
		child, exists := node[token]
		if !exists {
			child = map[string]any{}
			node[token] = child
		}
		var ok bool
		if node, ok = child.(map[string]any); !ok {
			return fmt.Errorf("pointer %s does not lead through objects", pointer)
		}
	}
	node[tokens[len(tokens)-1]] = value
	return nil
}

// reconstructDescribe applies the merge rule of describe pages. It takes every
// page of one answer in page order and returns the encoded complete document.
func reconstructDescribe(pages [][]byte) ([]byte, error) {
	type received struct {
		describeHeader
		Metadata     map[string]any     `json:"metadata"`
		Fragments    []describeFragment `json:"fragments"`
		SharedDeps   []describeFragment `json:"shared_deps"`
		Omitted      []any              `json:"omitted_relations"`
		SchemaDigest string             `json:"schema_digest"`
		Chunk        string             `json:"chunk"`
	}
	if len(pages) == 0 {
		return nil, errors.New("no describe pages")
	}
	parts := make([]received, len(pages))
	for i, data := range pages {
		part := &parts[i]
		if err := decodeExact(data, part); err != nil {
			return nil, err
		}
		if part.PageIndex != i+1 || part.TotalPages != len(pages) || part.Mode != parts[0].Mode || part.SchemaDigest != parts[0].SchemaDigest {
			return nil, fmt.Errorf("describe page %d does not continue the answer", i+1)
		}
	}
	switch parts[0].Mode {
	case chunkMode:
		var text strings.Builder
		for _, part := range parts {
			text.WriteString(part.Chunk)
		}
		data := []byte(text.String())
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != parts[0].SchemaDigest {
			return nil, errors.New("describe chunks do not match schema_digest")
		}
		return data, nil
	case fragmentMode:
	default:
		return nil, fmt.Errorf("unknown describe mode %q", parts[0].Mode)
	}
	document := parts[0].Metadata
	if document == nil {
		document = map[string]any{}
	}
	var omitted []any
	shared := make(map[string]string)
	values := make(map[string]any)
	for _, part := range parts {
		omitted = append(omitted, part.Omitted...)
		for _, fragment := range part.Fragments {
			if err := setPointer(document, fragment.Pointer, fragment.Value); err != nil {
				return nil, err
			}
		}
		for _, dependency := range part.SharedDeps {
			shape, err := schemaShape(dependency.Value)
			if err != nil {
				return nil, err
			}
			if previous, ok := shared[dependency.Pointer]; ok && previous != shape {
				return nil, fmt.Errorf("conflicting shared_deps at %s", dependency.Pointer)
			}
			shared[dependency.Pointer], values[dependency.Pointer] = shape, dependency.Value
		}
	}
	// Order puts each target before its descendants.
	for _, pointer := range slices.Sorted(maps.Keys(shared)) {
		existing, ok := lookupPointer(document, pointer)
		if !ok {
			if err := setPointer(document, pointer, values[pointer]); err != nil {
				return nil, err
			}
			continue
		}
		shape, err := schemaShape(existing)
		if err != nil {
			return nil, err
		}
		if shape != shared[pointer] {
			return nil, fmt.Errorf("conflicting shared_deps at %s", pointer)
		}
	}
	if len(omitted) != 0 {
		document[omittedMember] = omitted
	}
	return json.Marshal(document)
}
