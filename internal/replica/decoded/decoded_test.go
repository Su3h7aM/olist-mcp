package decoded

import "testing"

// A caller cannot change the bytes of a decoded value: the constructors copy the
// input, and Body returns a copy.
func TestDecodedValuesAreImmutable(t *testing.T) {
	record := []byte(`{"id":7,"nome":"A"}`)
	reference, err := ReferenceOf(record)
	if err != nil {
		t.Fatal(err)
	}
	record[0] = 'x'
	if got := string(reference.Body()); got != `{"id":7,"nome":"A"}` {
		t.Fatalf("the input changed the reference: %s", got)
	}
	body := reference.Body()
	body[0] = 'y'
	if got := string(reference.Body()); got != `{"id":7,"nome":"A"}` {
		t.Fatalf("the returned slice changed the reference: %s", got)
	}

	whole := []byte(`{"id":8,"nome":"B"}`)
	value, err := Whole(whole)
	if err != nil {
		t.Fatal(err)
	}
	whole[0] = 'z'
	if got := string(value.Body()); got != `{"id":8,"nome":"B"}` {
		t.Fatalf("the input changed the whole record: %s", got)
	}

	page := []byte(`{"id":9}`)
	collection, err := CollectionOf(page, nil)
	if err != nil || !collection.Present() || len(collection.Rows()) != 1 {
		t.Fatalf("collection %+v, %v", collection, err)
	}
	page[0] = 'w'
	if got := string(collection.Rows()[0]); got != `{"id":9}` {
		t.Fatalf("the input changed the collection: %s", got)
	}
}

// A partial record without an identity is no observation for the callers that use
// Optional (a list summary); every other invalid value stays an error.
func TestOptionalReference(t *testing.T) {
	// An absent key and a partial record are no observation; an explicit 0 or
	// null is a present reference that is not set, so the store clears the key.
	for _, raw := range []string{``, `{"numeroPedidoEcommerce":"X123"}`, `{"nome":"A"}`} {
		value, err := Optional([]byte(raw))
		if err != nil || value.Present() || value.ID() != 0 {
			t.Errorf("Optional(%q) = %+v, %v; want no observation", raw, value, err)
		}
	}
	for _, raw := range []string{`null`, `0`, `{"id":0}`} {
		value, err := Optional([]byte(raw))
		if err != nil || !value.Present() || value.Body() != nil {
			t.Errorf("Optional(%q) = %+v, %v; want a present reference with no row", raw, value, err)
		}
	}
	for _, raw := range []string{`-1`, `{"id":-1}`, `[{"id":1}]`, `"abc"`, `{"id":"abc"}`} {
		if value, err := Optional([]byte(raw)); err == nil {
			t.Errorf("Optional(%q) = %+v, want an error", raw, value)
		}
	}
	if value, err := Optional([]byte(`{"id":7,"nome":"A"}`)); err != nil || !value.Present() || value.ID() != 7 {
		t.Errorf("Optional record = %+v, %v", value, err)
	}
}
