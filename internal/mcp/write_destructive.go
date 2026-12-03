package mcp

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

//go:embed write_destructive.tsv
var destructiveTSV string

var destructiveOperations = mustLoadDestructiveOperations()

func parseTSVRows(table string, columns int) ([][]string, error) {
	var rows [][]string
	seen := make(map[string]bool)
	for _, row := range strings.Split(strings.TrimSpace(table), "\n") {
		fields := strings.Split(row, "\t")
		if len(fields) != columns {
			return nil, fmt.Errorf("invalid TSV row: %q", row)
		}
		for _, field := range fields {
			if strings.TrimSpace(field) == "" {
				return nil, fmt.Errorf("invalid TSV row: %q", row)
			}
		}
		if seen[fields[0]] {
			return nil, fmt.Errorf("duplicate TSV key: %s", fields[0])
		}
		seen[fields[0]] = true
		rows = append(rows, fields)
	}
	return rows, nil
}

func parseDestructiveOperations(table string) (map[string]bool, error) {
	rows, err := parseTSVRows(table, 3)
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(rows))
	for _, fields := range rows {
		if fields[1] != "true" && fields[1] != "false" {
			return nil, fmt.Errorf("invalid destructive value for %s: %q", fields[0], fields[1])
		}
		result[fields[0]] = fields[1] == "true"
	}
	return result, nil
}

func mustLoadDestructiveOperations() map[string]bool {
	result, err := parseDestructiveOperations(destructiveTSV)
	if err != nil {
		panic(err)
	}
	count := 0
	for _, op := range catalog.Operations() {
		if !op.MirrorWrite() {
			continue
		}
		if _, ok := result[op.ID]; !ok {
			panic("missing destructive operation: " + op.ID)
		}
		count++
	}
	if len(result) != count {
		panic("unknown destructive operation")
	}
	return result
}

func destructiveHint(operations []catalog.Operation) bool {
	for _, op := range operations {
		if destructiveOperations[op.ID] {
			return true
		}
	}
	return false
}
