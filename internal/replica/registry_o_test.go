package replica

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestGroupOTableNames(t *testing.T) {
	for _, spec := range parityGroupO() {
		op, ok := catalog.ByID(spec.ListOperation)
		if !ok {
			t.Fatalf("missing catalog operation %s", spec.ListOperation)
		}
		if table, ok := vocabulary.TableOf(resourcePath(op.Path)); !ok || table != spec.TableName() {
			t.Errorf("%s: expected vocabulary table %q, got %q", op.Path, table, spec.TableName())
		}
	}
}

// resourcePath drops the path parameters, so a child route names the resource
// path that the vocabulary reviews.
func resourcePath(path string) string {
	var kept []string
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part != "" && !strings.HasPrefix(part, "{") {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}

func TestGroupORegistry(t *testing.T) {
	for _, test := range []struct {
		resource  Resource
		parent    Resource
		parentKey string
	}{
		{crmActions, crmSubjects, "crm_subject_id"},
		{crmAnnotations, crmSubjects, "crm_subject_id"},
	} {
		spec, ok := ResourceByName(test.resource.Name)
		if !ok || spec.Parent != test.parent || spec.ListOperation == "" || spec.StoreParentPage == nil || spec.StorePage != nil {
			t.Fatalf("CRM registry entry %s is incomplete: %+v", test.resource.Name, spec)
		}
		if len(spec.Relations) == 0 || spec.Relations[0] != (ResourceRelation{test.parentKey, test.parent}) {
			t.Fatalf("CRM registry relations %s: %+v", test.resource.Name, spec.Relations)
		}
		if column, ok := spec.ParentColumn(); !ok || column != test.parentKey {
			t.Fatalf("CRM parent column %s: %q %t", test.resource.Name, column, ok)
		}
	}
	action, _ := ResourceByName(crmActions.Name)
	if action.Detail.Operation != GetCRMAction || action.Detail.Store == nil {
		t.Fatalf("CRM action detail is not registered: %+v", action.Detail)
	}
	want := map[string]Resource{"crm_subject_id": crmSubjects, "contact_id": Contacts, "user_id": users, "responsible_user_id": users}
	for _, relation := range action.Relations {
		if target, ok := want[relation.Column]; !ok || target != relation.Target {
			t.Fatalf("CRM action relation %+v is not a documented reference", relation)
		}
		delete(want, relation.Column)
	}
	if len(want) != 0 {
		t.Fatalf("CRM action relations are missing: %v", want)
	}
	annotation, _ := ResourceByName(crmAnnotations.Name)
	if annotation.Detail.Operation != "" || annotation.Detail.Store != nil {
		t.Fatalf("CRM annotation has a detail route: %+v", annotation.Detail)
	}
	subject, _ := ResourceByName(crmSubjects.Name)
	if subject.MarkerOperation != ListCRMMarkers || subject.StoreMarkers == nil {
		t.Fatalf("CRM subject markers are not registered: %q", subject.MarkerOperation)
	}
}

// TestCRMReadEnums keeps the read model of the MCP on the contract: an enum
// column names its scope, and ingestion already writes the reviewed slug.
func TestCRMReadEnums(t *testing.T) {
	spec, ok := ResourceByName(crmActions.Name)
	if !ok {
		t.Fatal("CRM actions are not registered")
	}
	enums := spec.ReadEnums()
	if enums["date_type"].Scope != crmActionDetailType || !enums["date_type"].Slug {
		t.Fatalf("CRM action date type is not a typed enum: %+v", enums)
	}
	for _, column := range []string{"description", "action_completed", "date", "created_at", "completed_at"} {
		if _, isEnum := enums[column]; isEnum {
			t.Fatalf("CRM action column %q is reported as an enum", column)
		}
	}
}

func TestDecodeCRMPages(t *testing.T) {
	action := `{"itens":[{"id":7,"descricao":"Call","acaoConcluida":true}],"paginacao":{"limit":1,"offset":0,"total":2}}`
	page, err := decodeCRMActionPage([]byte(action), 1, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 2 || page.TotalUnknown {
		t.Fatalf("decode CRM action page: %+v %v", page, err)
	}
	annotation := `{"itens":[{"id":9,"anotacao":"Note"}],"paginacao":{"limit":1,"offset":0,"total":1}}`
	if page, err := decodeCRMAnnotationPage([]byte(annotation), 1, 0); err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("decode CRM annotation page: %+v %v", page, err)
	}
	for name, body := range map[string]string{
		"array":        `[{"id":7}]`,
		"null":         `{"itens":null,"paginacao":{"limit":1,"offset":0,"total":0}}`,
		"missing id":   `{"itens":[{"descricao":"Call"}],"paginacao":{"limit":1,"offset":0,"total":1}}`,
		"duplicate id": `{"itens":[{"id":7,"descricao":"Call"},{"id":7,"descricao":"Call"}],"paginacao":{"limit":2,"offset":0,"total":2}}`,
		"short page":   `{"itens":[],"paginacao":{"limit":1,"offset":0,"total":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeCRMActionPage([]byte(body), 1, 0); err == nil {
				t.Fatal("invalid CRM action page was accepted")
			}
			if _, err := decodeCRMAnnotationPage([]byte(body), 1, 0); err == nil {
				t.Fatal("invalid CRM annotation page was accepted")
			}
		})
	}
}

func TestCRMTime(t *testing.T) {
	for _, test := range []struct {
		raw  string
		want time.Time
	}{
		{`"2026-03-04T05:06:07Z"`, time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)},
		{`"2026-03-04 05:06:07"`, time.Date(2026, 3, 4, 8, 6, 7, 0, time.UTC)},
		{`"2026-03-04"`, time.Date(2026, 3, 4, 3, 0, 0, 0, time.UTC)},
	} {
		got, err := crmTime(json.RawMessage(test.raw))
		if err != nil || got == nil || !got.Equal(test.want) {
			t.Errorf("crmTime(%s) = %v, %v; want %v", test.raw, got, err, test.want)
		}
	}
	for _, raw := range []string{``, `null`, `""`, `"0000-00-00"`, `"0000-00-00 00:00:00"`} {
		if got, err := crmTime(json.RawMessage(raw)); err != nil || got != nil {
			t.Errorf("crmTime(%s) = %v, %v; want no value", raw, got, err)
		}
	}
	for _, raw := range []string{`"2026-13-04"`, `"yesterday"`, `20260304`} {
		if _, err := crmTime(json.RawMessage(raw)); err == nil {
			t.Errorf("crmTime accepted %s", raw)
		}
	}
}

func TestOlistReference(t *testing.T) {
	for _, raw := range []string{`42`, `"42"`} {
		if got, err := olistReference(json.RawMessage(raw)); err != nil || !got.Present() || string(got.Body()) != `{"id":42}` {
			t.Errorf("olistReference(%s) = %+v, %v", raw, got, err)
		}
	}
	// A present 0 or null is an unset reference; an absent key is no observation.
	for _, raw := range []string{`0`, `"0"`, `null`, `{"id":0}`, `{"id":null}`} {
		if got, err := olistReference(json.RawMessage(raw)); err != nil || !got.Present() || got.Body() != nil {
			t.Errorf("olistReference(%s) = %+v, %v; want a present reference with no row", raw, got, err)
		}
	}
	if got, err := olistReference(nil); err != nil || got.Present() {
		t.Errorf("absent key = %+v, %v; want no observation", got, err)
	}
	// A record must name its identity: an object without an id is no reference.
	for _, raw := range []string{`-1`, `"-1"`, `"1,5"`, `true`, `[{"id":7}]`, `{"id":-1}`, `{"id":"x"}`, `{}`, `{"nome":"Product"}`} {
		if got, err := olistReference(json.RawMessage(raw)); err == nil {
			t.Errorf("olistReference(%s) = %+v; want an error", raw, got)
		}
	}
	if got, err := olistReference(json.RawMessage(`{"id":7,"nome":"A"}`)); err != nil || string(got.Body()) != `{"id":7,"nome":"A"}` {
		t.Errorf("record reference = %+v, %v", got, err)
	}
}

// The decoder checks the identity only: a property that the contract does not
// list stays in raw (0109 rule 1).
func TestCRMActionFieldValidation(t *testing.T) {
	for name, body := range map[string]string{
		"missing id": `{"descricao":"Call"}`,
		"array":      `[]`,
		"zero id":    `{"id":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := crmActionFields([]byte(body)); err == nil {
				t.Fatal("invalid CRM action was accepted")
			}
		})
	}
	for name, body := range map[string]string{
		"missing id": `{"anotacao":"Note"}`,
		"zero id":    `{"id":0}`,
	} {
		t.Run("annotation "+name, func(t *testing.T) {
			if _, _, err := crmAnnotationFields([]byte(body)); err == nil {
				t.Fatal("invalid CRM annotation was accepted")
			}
		})
	}
	for name, body := range map[string]string{
		"action":     `{"id":7,"tipoData":"D","unlisted":{"a":1}}`,
		"annotation": `{"id":1,"data":null,"autor":"me"}`,
	} {
		t.Run("undocumented "+name, func(t *testing.T) {
			if _, _, err := crmActionFields([]byte(body)); err != nil {
				t.Fatalf("refused an undocumented key: %v", err)
			}
			if _, _, err := crmAnnotationFields([]byte(body)); err != nil {
				t.Fatalf("refused an undocumented key: %v", err)
			}
		})
	}
	if _, id, err := crmActionFields([]byte(`{"id":7,"tipoData":"D"}`)); err != nil || id != 7 {
		t.Fatalf("CRM action detail identity: %d, %v", id, err)
	}
}
