package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

type resolvedEnum struct {
	typ            string
	entries        []labels.Entry
	labelSource    labels.Source
	directXEnum    bool
	codes          []string
	unlabeledCodes []string
}

func runLabels(specPath, overridesPath, outPath, reportPath, docsPath string, check bool) error {
	overridesData, err := os.ReadFile(overridesPath)
	if err != nil {
		return err
	}
	overrides, err := labels.ParseOverrides(overridesData)
	if err != nil {
		return err
	}
	formattedOverrides, err := labels.FormatOverrides(overrides)
	if err != nil {
		return err
	}
	if check && !bytes.Equal(overridesData, formattedOverrides) {
		return fmt.Errorf("%s is not formatted deterministically", overridesPath)
	}

	if specPath == "" {
		if !check {
			// Offline regenerate: refresh report from committed catalog + overrides.
			report, err := labels.RenderUnlabeledReport(labels.SpecSHA256, labels.AuditEntries(), overrides)
			if err != nil {
				return err
			}
			return os.WriteFile(reportPath, []byte(report), 0o644)
		}
		return checkLabelsOffline(overrides, reportPath, docsPath)
	}

	data, _, _, err := loadDocument(specPath)
	if err != nil {
		return err
	}
	generated, audit, hash, err := generateLabels(data)
	if err != nil {
		return err
	}
	report, err := labels.RenderUnlabeledReport(hash, audit, overrides)
	if err != nil {
		return err
	}
	if check {
		if err := checkFileMatch(outPath, generated); err != nil {
			return err
		}
		return checkFileMatch(reportPath, []byte(report))
	}
	if err := os.WriteFile(outPath, generated, 0o644); err != nil {
		return err
	}
	return os.WriteFile(reportPath, []byte(report), 0o644)
}

func checkLabelsOffline(overrides []labels.Override, reportPath, docsPath string) error {
	if labels.SpecSHA256 == "" {
		return errors.New("labels.SpecSHA256 is empty")
	}
	if labels.SpecSHA256 != catalog.SpecSHA256 {
		return fmt.Errorf("labels.SpecSHA256 (%s) != catalog.SpecSHA256 (%s)", labels.SpecSHA256, catalog.SpecSHA256)
	}
	if docsPath != "" {
		doc, err := os.ReadFile(docsPath)
		if err != nil {
			return err
		}
		if !strings.Contains(string(doc), "`"+labels.SpecSHA256+"`") {
			return fmt.Errorf("%s does not record labels.SpecSHA256 %s", docsPath, labels.SpecSHA256)
		}
	}
	if _, err := labels.New(overrides); err != nil {
		return err
	}
	report, err := labels.RenderUnlabeledReport(labels.SpecSHA256, labels.AuditEntries(), overrides)
	if err != nil {
		return err
	}
	return checkFileMatch(reportPath, []byte(report))
}

func checkFileMatch(path string, want []byte) error {
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%s is out of date; run scripts/labels", path)
	}
	return nil
}

func generateLabels(data []byte) ([]byte, []labels.AuditEntry, string, error) {
	doc, hash, err := parseDocument(data)
	if err != nil {
		return nil, nil, "", err
	}

	var audit []labels.AuditEntry
	documented := make(map[string]bool)

	// 1. Audit all component parameters.
	for _, name := range slices.Sorted(maps.Keys(doc.Components.Parameters)) {
		p := doc.Components.Parameters[name]
		if len(p.Schema.Enum) == 0 {
			continue
		}
		res, err := resolveEnum(p.Schema, p.EnumDescriptions, p.Description)
		if err != nil {
			return nil, nil, "", fmt.Errorf("components/parameters/%s: %w", name, err)
		}
		rememberLabels(documented, res.entries)
		audit = append(audit, labels.AuditEntry{
			Location:       "/components/parameters/" + name + "/schema",
			Kind:           "component-parameter",
			Field:          p.Name,
			Type:           res.typ,
			LabelSource:    res.labelSource,
			DirectXEnum:    res.directXEnum,
			Codes:          res.codes,
			UnlabeledCodes: res.unlabeledCodes,
		})
	}

	// 2. Audit and extract all component schemas.
	schemaFields := make(map[string][]labels.Field)
	schemaResources := inferSchemaResources(doc)
	for _, sname := range slices.Sorted(maps.Keys(doc.Components.Schemas)) {
		sdef := doc.Components.Schemas[sname]
		if err := auditSchemaNode(sdef, "/components/schemas/"+sname, sname, schemaResources[sname], "", &audit, documented); err != nil {
			return nil, nil, "", err
		}
		fmap, err := collectSchemaFields(doc.Components.Schemas, sdef, map[string]bool{sname: true})
		if err != nil {
			return nil, nil, "", fmt.Errorf("schema %s: %w", sname, err)
		}
		if len(fmap) == 0 {
			continue
		}
		var fields []labels.Field
		for _, fp := range slices.Sorted(maps.Keys(fmap)) {
			r := fmap[fp]
			fields = append(fields, labels.Field{
				Name:    fp,
				Type:    r.typ,
				Entries: r.entries,
			})
		}
		schemaFields[sname] = fields
	}

	// 3. Audit path parameters and collect resource fields with precedence:
	//    1 = 2xx response schema, 2 = requestBody schema, 3 = query/path parameter.
	type candidate struct {
		prio int
		res  resolvedEnum
	}
	resCandidates := make(map[string]map[string][]candidate)
	addCandidate := func(resource, field string, prio int, r resolvedEnum) {
		if field == "" {
			return
		}
		if resCandidates[resource] == nil {
			resCandidates[resource] = make(map[string][]candidate)
		}
		resCandidates[resource][field] = append(resCandidates[resource][field], candidate{prio: prio, res: r})
	}

	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		item := doc.Paths[path]
		resource := resourceOfPath(path)
		var common []parameter
		if raw, ok := item["parameters"]; ok {
			if err := json.Unmarshal(raw, &common); err != nil {
				return nil, nil, "", err
			}
		}
		for _, method := range []string{"delete", "get", "patch", "post", "put"} {
			raw, ok := item[method]
			if !ok {
				continue
			}
			var op operation
			if err := json.Unmarshal(raw, &op); err != nil {
				return nil, nil, "", err
			}
			// Audit inline parameters on this operation (preserve index in location).
			for i, p := range op.Parameters {
				if p.Ref == "" && len(p.Schema.Enum) > 0 {
					r, err := resolveEnum(p.Schema, p.EnumDescriptions, p.Description)
					if err != nil {
						return nil, nil, "", fmt.Errorf("%s %s param %s: %w", method, path, p.Name, err)
					}
					rememberLabels(documented, r.entries)
					audit = append(audit, labels.AuditEntry{
						Location:       fmt.Sprintf("/paths%s/%s/parameters[%d]/schema", path, method, i),
						Kind:           "path-parameter",
						Resource:       resource,
						Field:          p.Name,
						Type:           r.typ,
						LabelSource:    r.labelSource,
						DirectXEnum:    r.directXEnum,
						Codes:          r.codes,
						UnlabeledCodes: r.unlabeledCodes,
					})
				}
			}

			// Collect parameters (including common and $ref) as priority 3.
			for _, p := range append(slices.Clone(common), op.Parameters...) {
				if p.Ref != "" {
					name, ok := strings.CutPrefix(p.Ref, "#/components/parameters/")
					if !ok {
						return nil, nil, "", fmt.Errorf("unsupported parameter reference %q", p.Ref)
					}
					p, ok = doc.Components.Parameters[name]
					if !ok || p.Ref != "" {
						return nil, nil, "", fmt.Errorf("unresolved parameter reference %q", name)
					}
				}
				if len(p.Schema.Enum) == 0 {
					continue
				}
				r, err := resolveEnum(p.Schema, p.EnumDescriptions, p.Description)
				if err != nil {
					return nil, nil, "", fmt.Errorf("%s %s param %s: %w", method, path, p.Name, err)
				}
				addCandidate(resource, p.Name, 3, r)
			}

			// Collect 2xx responses as priority 1.
			for _, status := range slices.Sorted(maps.Keys(op.Responses)) {
				if len(status) != 3 || status[0] != '2' {
					continue
				}
				resp := op.Responses[status]
				for _, ct := range slices.Sorted(maps.Keys(resp.Content)) {
					var mt mediaType
					if err := json.Unmarshal(resp.Content[ct], &mt); err != nil || mt.Schema == nil {
						continue
					}
					paginated := isPaginatedEnvelope(doc.Components.Schemas, *mt.Schema, map[string]bool{})
					fmap, err := collectSchemaFields(doc.Components.Schemas, *mt.Schema, map[string]bool{})
					if err != nil {
						return nil, nil, "", fmt.Errorf("%s %s response %s: %w", method, path, status, err)
					}
					for _, fp := range slices.Sorted(maps.Keys(fmap)) {
						fieldName := fp
						if paginated {
							fieldName = strings.TrimPrefix(fieldName, "itens.")
						}
						addCandidate(resource, fieldName, 1, fmap[fp])
					}
				}
			}

			// Collect requestBody as priority 2.
			if op.RequestBody != nil {
				for _, ct := range slices.Sorted(maps.Keys(op.RequestBody.Content)) {
					mt := op.RequestBody.Content[ct]
					if mt.Schema == nil {
						continue
					}
					fmap, err := collectSchemaFields(doc.Components.Schemas, *mt.Schema, map[string]bool{})
					if err != nil {
						return nil, nil, "", fmt.Errorf("%s %s requestBody: %w", method, path, err)
					}
					for _, fp := range slices.Sorted(maps.Keys(fmap)) {
						addCandidate(resource, fp, 2, fmap[fp])
					}
				}
			}
		}
	}

	// Merge candidates per (resource, field) at highest priority.
	resourceFields := make(map[string][]labels.Field)
	for _, res := range slices.Sorted(maps.Keys(resCandidates)) {
		fmap := resCandidates[res]
		var fields []labels.Field
		for _, field := range slices.Sorted(maps.Keys(fmap)) {
			cands := fmap[field]
			bestPrio := cands[0].prio
			for _, c := range cands[1:] {
				if c.prio < bestPrio {
					bestPrio = c.prio
				}
			}
			merged := make(map[string]labels.Entry)
			var typ string
			for _, c := range cands {
				if c.prio != bestPrio {
					continue
				}
				if typ == "" {
					typ = c.res.typ
				}
				for _, e := range c.res.entries {
					existing, ok := merged[e.Code]
					if !ok {
						merged[e.Code] = e
						continue
					}
					if existing.Label == "" && e.Label != "" {
						merged[e.Code] = e
						continue
					}
					if e.Label != "" && existing.Label != "" && existing.Label != e.Label {
						return nil, nil, "", fmt.Errorf("conflicting labels for (%s, %s, %q): %q vs %q", res, field, e.Code, existing.Label, e.Label)
					}
				}
			}
			entries := make([]labels.Entry, 0, len(merged))
			for _, code := range slices.Sorted(maps.Keys(merged)) {
				entries = append(entries, merged[code])
			}
			fields = append(fields, labels.Field{
				Name:    field,
				Type:    typ,
				Entries: entries,
			})
		}
		resourceFields[res] = fields
	}

	slices.SortFunc(audit, func(a, b labels.AuditEntry) int {
		return strings.Compare(a.Location, b.Location)
	})

	for _, scopes := range []map[string][]labels.Field{resourceFields, schemaFields} {
		for _, fields := range scopes {
			for _, field := range fields {
				rememberLabels(documented, field.Entries)
			}
		}
	}
	src, err := renderLabelsGo(hash, resourceFields, schemaFields, audit, slices.Sorted(maps.Keys(documented)))
	if err != nil {
		return nil, nil, "", err
	}
	return src, audit, hash, nil
}

func resourceOfPath(path string) string {
	var segs []string
	for _, s := range strings.Split(strings.Trim(path, "/"), "/") {
		if s == "" || (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) {
			continue
		}
		segs = append(segs, s)
	}
	return strings.Join(segs, "/")
}

func inferSchemaResources(doc document) map[string]string {
	refs := make(map[string]map[string]bool)
	var visit func(res string, s schema, seen map[string]bool)
	visit = func(res string, s schema, seen map[string]bool) {
		if s.Ref != "" {
			if name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/"); ok {
				if refs[name] == nil {
					refs[name] = make(map[string]bool)
				}
				refs[name][res] = true
				if !seen[name] {
					next := maps.Clone(seen)
					next[name] = true
					if target, exists := doc.Components.Schemas[name]; exists {
						visit(res, target, next)
					}
				}
			}
			return
		}
		for _, sub := range s.AllOf {
			visit(res, sub, seen)
		}
		for _, sub := range s.OneOf {
			visit(res, sub, seen)
		}
		for _, sub := range s.AnyOf {
			visit(res, sub, seen)
		}
		if s.Items != nil {
			visit(res, *s.Items, seen)
		}
		for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
			visit(res, s.Properties[k], seen)
		}
	}

	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		res := resourceOfPath(path)
		item := doc.Paths[path]
		for _, method := range []string{"delete", "get", "patch", "post", "put"} {
			raw, ok := item[method]
			if !ok {
				continue
			}
			var op operation
			if err := json.Unmarshal(raw, &op); err != nil {
				continue
			}
			for _, status := range slices.Sorted(maps.Keys(op.Responses)) {
				for _, ct := range slices.Sorted(maps.Keys(op.Responses[status].Content)) {
					var mt mediaType
					if json.Unmarshal(op.Responses[status].Content[ct], &mt) == nil && mt.Schema != nil {
						visit(res, *mt.Schema, map[string]bool{})
					}
				}
			}
			if op.RequestBody != nil {
				for _, ct := range slices.Sorted(maps.Keys(op.RequestBody.Content)) {
					mt := op.RequestBody.Content[ct]
					if mt.Schema != nil {
						visit(res, *mt.Schema, map[string]bool{})
					}
				}
			}
		}
	}

	out := make(map[string]string, len(refs))
	for name, set := range refs {
		list := slices.Sorted(maps.Keys(set))
		if len(list) == 1 {
			out[name] = list[0]
		}
	}
	return out
}

func isPaginatedEnvelope(schemas map[string]schema, s schema, seen map[string]bool) bool {
	if s.Ref != "" {
		name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/")
		if !ok || seen[name] {
			return false
		}
		target, exists := schemas[name]
		if !exists {
			return false
		}
		next := maps.Clone(seen)
		next[name] = true
		return isPaginatedEnvelope(schemas, target, next)
	}
	_, hasItens := s.Properties["itens"]
	_, hasPag := s.Properties["paginacao"]
	if hasItens && hasPag {
		return true
	}
	for _, sub := range s.AllOf {
		if isPaginatedEnvelope(schemas, sub, seen) {
			return true
		}
	}
	return false
}

func auditSchemaNode(s schema, location, schemaName, resource, fieldPath string, out *[]labels.AuditEntry, documented map[string]bool) error {
	if len(s.Enum) > 0 {
		r, err := resolveEnum(s, nil, "")
		if err != nil {
			return fmt.Errorf("%s: %w", location, err)
		}
		rememberLabels(documented, r.entries)
		*out = append(*out, labels.AuditEntry{
			Location:       location,
			Kind:           "schema",
			Resource:       resource,
			Schema:         schemaName,
			Field:          fieldPath,
			Type:           r.typ,
			LabelSource:    r.labelSource,
			DirectXEnum:    r.directXEnum,
			Codes:          r.codes,
			UnlabeledCodes: r.unlabeledCodes,
		})
	}
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		fp := k
		if fieldPath != "" {
			fp = fieldPath + "." + k
		}
		if err := auditSchemaNode(s.Properties[k], location+"/properties/"+k, schemaName, resource, fp, out, documented); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := auditSchemaNode(*s.Items, location+"/items", schemaName, resource, fieldPath, out, documented); err != nil {
			return err
		}
	}
	for i, sub := range s.AllOf {
		if err := auditSchemaNode(sub, fmt.Sprintf("%s/allOf[%d]", location, i), schemaName, resource, fieldPath, out, documented); err != nil {
			return err
		}
	}
	for i, sub := range s.OneOf {
		if err := auditSchemaNode(sub, fmt.Sprintf("%s/oneOf[%d]", location, i), schemaName, resource, fieldPath, out, documented); err != nil {
			return err
		}
	}
	for i, sub := range s.AnyOf {
		if err := auditSchemaNode(sub, fmt.Sprintf("%s/anyOf[%d]", location, i), schemaName, resource, fieldPath, out, documented); err != nil {
			return err
		}
	}
	return nil
}

func collectSchemaFields(schemas map[string]schema, s schema, seen map[string]bool) (map[string]resolvedEnum, error) {
	if s.Ref != "" {
		name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/")
		if !ok {
			return nil, fmt.Errorf("unsupported schema reference %q", s.Ref)
		}
		if seen[name] {
			return nil, nil
		}
		target, exists := schemas[name]
		if !exists {
			return nil, fmt.Errorf("unresolved schema reference %q", name)
		}
		next := maps.Clone(seen)
		next[name] = true
		return collectSchemaFields(schemas, target, next)
	}

	fields := make(map[string]resolvedEnum)
	// In allOf, later members override earlier members for the same field path.
	for _, sub := range s.AllOf {
		subFields, err := collectSchemaFields(schemas, sub, seen)
		if err != nil {
			return nil, err
		}
		maps.Copy(fields, subFields)
	}
	for _, list := range [][]schema{s.OneOf, s.AnyOf} {
		for _, sub := range list {
			subFields, err := collectSchemaFields(schemas, sub, seen)
			if err != nil {
				return nil, err
			}
			for k, v := range subFields {
				if _, exists := fields[k]; !exists {
					fields[k] = v
				}
			}
		}
	}
	if len(s.Enum) > 0 {
		r, err := resolveEnum(s, nil, "")
		if err != nil {
			return nil, err
		}
		fields[""] = r
	}
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		subFields, err := collectSchemaFields(schemas, s.Properties[k], seen)
		if err != nil {
			return nil, err
		}
		for sk, sv := range subFields {
			fp := k
			if sk != "" {
				fp = k + "." + sk
			}
			fields[fp] = sv
		}
	}
	if s.Items != nil {
		subFields, err := collectSchemaFields(schemas, *s.Items, seen)
		if err != nil {
			return nil, err
		}
		maps.Copy(fields, subFields)
	}
	return fields, nil
}

func resolveEnum(s schema, parentXEnum []string, parentDesc string) (resolvedEnum, error) {
	typ, err := inferEnumType(s)
	if err != nil {
		return resolvedEnum{}, err
	}
	codes := make([]string, len(s.Enum))
	for i, raw := range s.Enum {
		code, err := formatEnumValue(raw)
		if err != nil {
			return resolvedEnum{}, err
		}
		codes[i] = code
	}

	// Source 1: x-enumDescriptions (direct on schema, then on parent parameter).
	xEnum := s.EnumDescriptions
	directX := len(xEnum) > 0
	if !directX && len(parentXEnum) > 0 {
		xEnum = parentXEnum
	}
	if len(xEnum) > 0 {
		if len(xEnum) != len(codes) {
			return resolvedEnum{}, fmt.Errorf("x-enumDescriptions length %d != enum length %d", len(xEnum), len(codes))
		}
		entries := make([]labels.Entry, len(codes))
		var unlabeled []string
		for i, code := range codes {
			lbl := cleanEnumDescription(code, xEnum[i])
			src := labels.SourceEnumDescription
			if lbl == "" {
				src = ""
				unlabeled = append(unlabeled, code)
			}
			entries[i] = labels.Entry{Code: code, Label: lbl, Source: src}
		}
		return resolvedEnum{
			typ:            typ,
			entries:        entries,
			labelSource:    labels.SourceEnumDescription,
			directXEnum:    directX,
			codes:          codes,
			unlabeledCodes: unlabeled,
		}, nil
	}

	// Source 2: field or parameter description.
	desc := s.Description
	if strings.TrimSpace(desc) == "" {
		desc = parentDesc
	}
	parsed := parseDescriptionLabels(desc, codes)
	entries := make([]labels.Entry, len(codes))
	var unlabeled []string
	anyLabeled := false
	for i, code := range codes {
		lbl := parsed[code]
		var src labels.Source
		if lbl != "" {
			src = labels.SourceDescription
			anyLabeled = true
		} else {
			unlabeled = append(unlabeled, code)
		}
		entries[i] = labels.Entry{Code: code, Label: lbl, Source: src}
	}
	var labelSource labels.Source
	if anyLabeled {
		labelSource = labels.SourceDescription
	}
	return resolvedEnum{
		typ:            typ,
		entries:        entries,
		labelSource:    labelSource,
		directXEnum:    false,
		codes:          codes,
		unlabeledCodes: unlabeled,
	}, nil
}

func cleanEnumDescription(code, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(s, code+" - "); ok {
		return strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(s, code+" -"); ok {
		return strings.TrimSpace(rest)
	}
	return s
}

var (
	reBulletQuoted = regexp.MustCompile(`^-\s+"([^"]*)"(?:\s+\([^)]*\))?\s+-\s+(.+)$`)
	reBulletPlain  = regexp.MustCompile(`^-\s+([^\s-]+)\s+-\s+(.+)$`)
	reEquals       = regexp.MustCompile(`(?:^|[(,;\s])([A-Za-z0-9_]+)\s*=\s*([^,;)\n]+)`)
	reParen        = regexp.MustCompile(`(?:^|[:,;\s])([A-Za-z0-9_]+)\s+\(([^()]+)\)`)
)

func parseDescriptionLabels(desc string, codes []string) map[string]string {
	if strings.TrimSpace(desc) == "" {
		return nil
	}
	valid := make(map[string]bool, len(codes))
	for _, c := range codes {
		valid[c] = true
	}
	found := make(map[string]string)

	// 1. Line-based bullets: `- "code" [(vazio)] - Label` or `- code - Label`
	for _, line := range strings.Split(desc, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "-") {
			continue
		}
		if m := reBulletQuoted.FindStringSubmatch(line); m != nil {
			code, lbl := m[1], strings.TrimSpace(m[2])
			if valid[code] && lbl != "" {
				found[code] = lbl
			}
			continue
		}
		if m := reBulletPlain.FindStringSubmatch(line); m != nil {
			code, lbl := m[1], strings.TrimSpace(m[2])
			if valid[code] && lbl != "" {
				found[code] = lbl
			}
		}
	}
	if len(found) == len(valid) {
		return found
	}

	// 2. Inline equals: `0 = Pedido de Venda, 1 = PDV`
	for _, m := range reEquals.FindAllStringSubmatch(desc, -1) {
		code, lbl := m[1], strings.TrimSpace(strings.TrimRight(m[2], "."))
		if valid[code] && lbl != "" && found[code] == "" {
			found[code] = lbl
		}
	}
	if len(found) == len(valid) {
		return found
	}

	// 3. Inline parenthesized: `E (entrada), S (saída) ou B (balanço)`
	for _, m := range reParen.FindAllStringSubmatch(desc, -1) {
		code, lbl := m[1], strings.TrimSpace(m[2])
		if valid[code] && lbl != "" && !strings.EqualFold(lbl, "vazio") && found[code] == "" {
			found[code] = lbl
		}
	}
	return found
}

func renderLabelsGo(hash string, resourceFields, schemaFields map[string][]labels.Field, audit []labels.AuditEntry, documented []string) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by cataloggen -mode labels. DO NOT EDIT.\npackage labels\n\nconst SpecSHA256 = %q\n\n", hash)

	fmt.Fprintln(&b, "var documentedLabels = []string{")
	for _, label := range documented {
		fmt.Fprintf(&b, "%q,\n", label)
	}
	b.WriteString("}\n\n")

	writeFieldMap(&b, "resourceFields", resourceFields)
	b.WriteString("\n")
	writeFieldMap(&b, "schemaFields", schemaFields)
	b.WriteString("\nvar auditEntries = []AuditEntry{\n")
	for _, a := range audit {
		fmt.Fprintf(&b, "{Location:%q, Kind:%q, Resource:%q, Schema:%q, Field:%q, Type:%q, LabelSource:%q, DirectXEnum:%t, Codes:[]string{",
			a.Location, a.Kind, a.Resource, a.Schema, a.Field, a.Type, string(a.LabelSource), a.DirectXEnum)
		for _, c := range a.Codes {
			fmt.Fprintf(&b, "%q,", c)
		}
		b.WriteString("}, UnlabeledCodes:[]string{")
		for _, c := range a.UnlabeledCodes {
			fmt.Fprintf(&b, "%q,", c)
		}
		b.WriteString("}},\n")
	}
	b.WriteString("}\n")

	return format.Source(b.Bytes())
}

func writeFieldMap(b *bytes.Buffer, varName string, data map[string][]labels.Field) {
	fmt.Fprintf(b, "var %s = map[string][]Field{\n", varName)
	for _, key := range slices.Sorted(maps.Keys(data)) {
		fmt.Fprintf(b, "%q: {\n", key)
		for _, f := range data[key] {
			fmt.Fprintf(b, "{Name:%q, Type:%q, Entries:[]Entry{\n", f.Name, f.Type)
			for _, e := range f.Entries {
				fmt.Fprintf(b, "{Code:%q, Label:%q, Source:%q},\n", e.Code, e.Label, string(e.Source))
			}
			b.WriteString("}},\n")
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n")
}

func rememberLabels(set map[string]bool, entries []labels.Entry) {
	for _, e := range entries {
		if e.Label != "" {
			set[e.Label] = true
		}
	}
}
