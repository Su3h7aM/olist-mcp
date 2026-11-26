package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestGenerateReferencesAndDeterminism(t *testing.T) {
	spec := []byte(`{"paths":{"/things/{id}":{"parameters":[{"$ref":"#/components/parameters/id"}],"get":{"operationId":"list","parameters":[{"parameter":"status","name":"status","in":"query","schema":{"enum":["open","closed"]},"x-enumDescriptions":["Open","Closed"]}],"responses":{"200":{"content":{"application/json":{}}}}}}},"components":{"parameters":{"id":{"name":"id","in":"path","schema":{"type":"integer"}}}}}`)
	a, err := generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("output differs")
	}
	for _, part := range []string{`Name: "id"`, `Name: "status"`, `"open"`, `JSON: true`} {
		if !strings.Contains(string(a), part) {
			t.Errorf("output lacks %s", part)
		}
	}
}

func TestGenerateRejectsUnknownReference(t *testing.T) {
	_, err := generate([]byte(`{"paths":{"/x":{"get":{"operationId":"x","parameters":[{"$ref":"#/components/parameters/missing"}]}}}}`))
	if err == nil {
		t.Fatal("accepted unknown reference")
	}
}
