package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// writeMedia returns the media type of the request body of a write, or an empty
// string for a write without a body. The Gateway forwards only these types.
func writeMedia(raw json.RawMessage) (string, error) {
	var operation struct {
		Body *struct {
			Content map[string]json.RawMessage `json:"content"`
		} `json:"requestBody"`
	}
	if err := json.Unmarshal(raw, &operation); err != nil || operation.Body == nil {
		return "", err
	}
	if len(operation.Body.Content) != 1 {
		return "", fmt.Errorf("write request must declare exactly one media type")
	}
	media := slices.Collect(maps.Keys(operation.Body.Content))[0]
	if media != "application/json" && media != "multipart/form-data" {
		return "", fmt.Errorf("unsupported write request media type %q", media)
	}
	return media, nil
}
