package replica

import (
	"fmt"
	"strings"
	"testing"
)

func TestDecodeReferenceArray(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `[{}]`, `[{"id":1},{"id":1}]`} {
		if _, err := decodeReferenceArray([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	var items []string
	for i := 1; i <= 101; i++ {
		items = append(items, fmt.Sprintf(`{"id":%d}`, i))
	}
	page, err := decodeReferenceArray([]byte("["+strings.Join(items, ",")+"]"), 100, 0)
	if err != nil || len(page.Items) != 101 || page.Page.Total != 101 {
		t.Fatalf("array page gave %d items, total %d: %v", len(page.Items), page.Page.Total, err)
	}
	if _, err := decodeReferenceArray([]byte(`[]`), 100, 0); err != nil {
		t.Fatalf("empty reference array: %v", err)
	}
}
