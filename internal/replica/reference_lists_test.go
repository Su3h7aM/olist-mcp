package replica

import (
	"fmt"
	"strings"
	"testing"
)

func TestDecodeDepositList(t *testing.T) {
	spec, ok := ResourceByName(deposits.Name)
	if !ok || spec.DecodePage == nil {
		t.Fatalf("%s is not registered with a list decoder", deposits.Name)
	}
	decode := func(body string) (ListPage, error) {
		return spec.DecodePage([]byte(body), 100, 0)
	}
	// The live shape of 2026-11-29: an object with itens and no paginacao.
	live := `{"itens":[{"id":8,"descricao":"Fictional deposit","padrao":true,"desconsideraSaldo":false,"possuiReserva":true,"tipo":"P","conta":"Fictional company"}]}`
	items := `[{"id":8,"descricao":"Listed deposit"},{"id":9,"descricao":"Second deposit"}]`
	page := `{"itens":` + items + `,"paginacao":{"limit":100,"offset":0,"total":2}}`
	for name, test := range map[string]struct {
		body  string
		items int64
	}{
		"live object": {live, 1},
		"array":       {items, 2},
		"page":        {page, 2},
	} {
		decoded, err := decode(test.body)
		if err != nil || int64(len(decoded.Items)) != test.items || decoded.Page.Total != test.items {
			t.Errorf("%s: got %d items, total %d: %v", name, len(decoded.Items), decoded.Page.Total, err)
		}
	}
	// An unpaginated list can hold more records than one page of the paged lists.
	var many []string
	for i := 1; i <= 101; i++ {
		many = append(many, fmt.Sprintf(`{"id":%d}`, i))
	}
	decoded, err := decode("[" + strings.Join(many, ",") + "]")
	if err != nil || len(decoded.Items) != 101 || decoded.Page.Total != 101 {
		t.Errorf("long array gave %d items, total %d: %v", len(decoded.Items), decoded.Page.Total, err)
	}
	if _, err := decode(`[]`); err != nil {
		t.Errorf("empty deposit array: %v", err)
	}
	// A shape problem names the keys of the object and never a value.
	for name, test := range map[string]struct{ body, want string }{
		"itens is not an array": {`{"itens":{"id":8},"paginacao":{}}`, "got itens of an object"},
		"other object":          {`{"dados":"fictional value"}`, "got object with keys [dados]"},
		"null":                  {`null`, "got null"},
		"string":                {`"fictional value"`, "got a string"},
		"short page":            {`{"itens":` + items + `,"paginacao":{"total":3}}`, "the page total does not match its records"},
	} {
		_, err := decode(test.body)
		if err == nil || !strings.Contains(err.Error(), "deposits list: expected array or page, "+test.want) {
			t.Errorf("%s: error %v does not say %q", name, err, test.want)
		}
		if strings.Contains(err.Error(), "fictional") {
			t.Errorf("%s: the error holds a value of the body: %v", name, err)
		}
	}
	for _, body := range []string{`{}`, `[{}]`, `[{"id":1},{"id":1}]`} {
		if _, err := decode(body); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
