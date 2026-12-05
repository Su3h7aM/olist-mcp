package replica

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestObservedContactPeople(t *testing.T) {
	for _, test := range []struct {
		name     string
		body     string
		observed bool
		rows     int
		fails    bool
	}{
		{name: "absent", body: `{"id":1}`},
		{name: "null", body: `{"id":1,"contatos":null}`},
		{name: "empty", body: `{"id":1,"contatos":[]}`, observed: true},
		{name: "documented", observed: true, rows: 1,
			body: `{"id":1,"contatos":[{"id":7,"nome":"A","telefone":"1","ramal":"2","email":"a@example.invalid","setor":"Sales"}]}`},
		{name: "no identity", body: `{"id":1,"contatos":[{"nome":"A"}]}`, observed: true, rows: 1},
		{name: "null identity", body: `{"id":1,"contatos":[{"id":null}]}`, observed: true, rows: 1},
		// The contract documents an array; one object is one person (0109 rule 4).
		{name: "one object", body: `{"contatos":{"id":7}}`, observed: true, rows: 1},
		{name: "object without identity", body: `{"contatos":{}}`, observed: true, rows: 1},
		{name: "null element", body: `{"contatos":[null]}`, fails: true},
		{name: "zero identity", body: `{"contatos":[{"id":0}]}`, fails: true},
		{name: "text identity", body: `{"contatos":[{"id":"7"}]}`, fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var f fields
			if err := json.Unmarshal([]byte(test.body), &f); err != nil {
				t.Fatal(err)
			}
			people, observed, err := observedContactPeople(f)
			if test.fails {
				if err == nil {
					t.Fatal("accepted an invalid people field")
				}
				return
			}
			if err != nil || observed != test.observed || len(people) != test.rows {
				t.Fatalf("observed=%t rows=%d: %v", observed, len(people), err)
			}
		})
	}
}

// TestContactParitySpecs is the registry data of group d: a child that the
// contact detail fills, and the typed fields the contact rows carry.
func TestContactParitySpecs(t *testing.T) {
	spec, ok := ResourceByName(contactPeople.Name)
	if !ok {
		t.Fatal("contact people are not registered")
	}
	if spec.ListOperation != "" || spec.Detail.Operation != "" {
		t.Error("contact people have no standalone route")
	}
	if spec.Parent.Name != Contacts.Name || len(spec.Relations) != 1 ||
		spec.Relations[0].Column != "contact_id" || spec.Relations[0].Target.Name != Contacts.Name {
		t.Fatalf("contact people relations = %+v", spec.Relations)
	}
	for _, operation := range []string{ListContactPeople, GetContactPeople} {
		if !slices.Contains(spec.ChildOperations, operation) {
			t.Errorf("contact people do not record %s", operation)
		}
	}
	if len(spec.typedFields) != 5 {
		t.Errorf("contact people store %d typed fields, want the five documented ones", len(spec.typedFields))
	}

	contacts, ok := ResourceByName(Contacts.Name)
	if !ok {
		t.Fatal("contacts are not registered")
	}
	columns := make(map[string]bool)
	for _, field := range contacts.typedFields {
		columns[field.column] = true
	}
	for _, column := range []string{"trade_name", "state_registration", "mobile_phone", "crm_status", "credit_limit_amount", "created_at", "address", "birth_date"} {
		if !columns[column] {
			t.Errorf("contacts have no typed column %q", column)
		}
	}
	list := projectFields(contacts.typedFields, false, "p", "list_item")
	for _, column := range []string{",trade_name", ",crm_status"} {
		if !strings.Contains(list.columns, column) {
			t.Errorf("contact list does not project %q", column)
		}
	}
	for _, column := range []string{",profession", ",birth_date", ",billing_address"} {
		if strings.Contains(list.columns, column) {
			t.Errorf("contact list projects the detail-only column %q", column)
		}
	}
	detail := projectFields(contacts.typedFields, true, "p", "detail")
	for _, column := range []string{",profession", ",birth_date", ",billing_address"} {
		if !strings.Contains(detail.columns, column) {
			t.Errorf("contact detail does not project %q", column)
		}
	}
	if len(contacts.Relations) != 2 {
		t.Fatalf("contacts relations = %+v", contacts.Relations)
	}
}
