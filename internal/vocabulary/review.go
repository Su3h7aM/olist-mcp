package vocabulary

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

// ParseReview reads tab-separated kind, scope, quoted upstream name and English
// name. A relation row carries a fifth column, the table it targets.
func ParseReview(data string) (names, targets map[Key]string, err error) {
	names = make(map[Key]string)
	targets = make(map[Key]string)
	for i, line := range strings.Split(data, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		relation := parts[0] == string(Relation)
		if len(parts) != 4 && !(relation && len(parts) == 5) {
			return nil, nil, fmt.Errorf("vocabulary overrides line %d: expected four tab-separated columns", i+1)
		}
		upstream, err := strconv.Unquote(parts[2])
		if err != nil || parts[3] == "" || parts[0] == "" || parts[1] == "" {
			return nil, nil, fmt.Errorf("vocabulary overrides line %d: invalid row", i+1)
		}
		if parts[1] == "-" {
			parts[1] = ""
		}
		key := Key{Kind(parts[0]), parts[1], upstream}
		if _, exists := names[key]; exists {
			return nil, nil, fmt.Errorf("vocabulary overrides line %d: duplicate %s", i+1, key)
		}
		names[key] = parts[3]
		if relation {
			targets[key] = parts[4]
		}
	}
	return names, targets, nil
}

// RelationTargets returns the reviewed target table of each relation row.
func RelationTargets() (map[Key]string, error) {
	_, targets, err := ParseReview(review)
	return targets, err
}

// ReviewRow formats a key as one review-file row.
func ReviewRow(key Key, english string) string {
	scope := key.Scope
	if scope == "" {
		scope = "-"
	}
	return fmt.Sprintf("%s\t%s\t%q\t%s", key.Kind, scope, key.Olist, english)
}

// Coverage checks the embedded review data against the pinned inventory.
func Coverage() ([]Key, error) {
	_, missing, err := ReviewInventory(inventory, review)
	return missing, err
}

// ReviewInventory validates review data against spec entries. It returns one key
// for each missing review row, including enum labels.
func ReviewInventory(items []Item, review string) (*Dictionary, []Key, error) {
	names, _, err := ParseReview(review)
	if err != nil {
		return nil, nil, err
	}
	d := &Dictionary{forward: make(map[Key]string, len(items)), reverse: make(map[Key]string, len(items))}
	used := make(map[Key]bool)
	missing := make(map[Key]bool)
	for _, item := range items {
		if item.Kind == Path {
			continue
		}
		key := item.Key
		name, found := names[key]
		if !found {
			switch item.Kind {
			case Field, Query, PathParameter:
				key.Scope = ""
				name = names[key]
			case Enum:
				if item.Label != "" {
					name, _ = labels.ReviewedLabel(item.Label)
				} else if name, err = labels.ReviewedCode(item.LabelScope, item.Olist); err != nil {
					return nil, nil, err
				}
				if name == "" && item.Label != "" {
					missing[Key{Kind: LabelReview, Olist: item.Label}] = true
					continue
				}
			}
		}
		used[key] = true
		if name == "" || name == "-" {
			missing[key] = true
			continue
		}
		if !validName(item, name) {
			return nil, nil, fmt.Errorf("%s has invalid Gateway name %q (suffix %q)", item.Key, name, item.Suffix)
		}
		if err := d.add(item.Key, name); err != nil {
			return nil, nil, err
		}
	}
	for _, key := range sortedKeys(names) {
		if !used[key] {
			return nil, nil, fmt.Errorf("stale vocabulary override %s", key)
		}
	}
	if err := d.addPaths(items); err != nil {
		return nil, nil, err
	}
	return d, sortedKeys(missing), nil
}

func (d *Dictionary) addPaths(items []Item) error {
	shapes := make(map[string]string)
	for _, item := range items {
		if item.Kind == Resource {
			if err := d.checkResourceParent(item); err != nil {
				return err
			}
		}
		if item.Kind != Path {
			continue
		}
		name, shape, ok := d.route(item)
		if !ok {
			continue
		}
		if other, exists := shapes[shape]; exists {
			return fmt.Errorf("paths %q and %q have the same Gateway template %q", other, item.Olist, shape)
		}
		shapes[shape] = item.Olist
		if err := d.add(Key{Kind: Path, Olist: item.Olist}, name); err != nil {
			return err
		}
	}
	return nil
}

func (d *Dictionary) checkResourceParent(item Item) error {
	name, ok := d.English(Resource, "", item.Olist)
	if !ok {
		return nil
	}
	parent := item.Olist
	for {
		index := strings.LastIndexByte(parent, '/')
		if index < 0 {
			return nil
		}
		parent = parent[:index]
		if label, exists := d.English(Resource, "", parent); exists && !strings.HasPrefix(name, label+"/") {
			return fmt.Errorf("%s maps to %q outside its parent %q", item.Key, name, label)
		}
	}
}

func sortedKeys[V any](items map[Key]V) []Key {
	return slices.SortedFunc(maps.Keys(items), CompareKeys)
}

// CompareKeys orders review keys by kind, scope and upstream name.
func CompareKeys(a, b Key) int {
	if c := strings.Compare(string(a.Kind), string(b.Kind)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Scope, b.Scope); c != 0 {
		return c
	}
	return strings.Compare(a.Olist, b.Olist)
}
