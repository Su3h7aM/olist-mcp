package olist

import (
	"strconv"
	"strings"
)

func ResourceID(path string) (string, int64) {
	resource, remainder, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	text, _, _ := strings.Cut(remainder, "/")
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return resource, 0
	}
	return resource, id
}
