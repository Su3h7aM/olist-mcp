package keyring

import (
	"strings"
	"testing"
)

const (
	newKey = "new:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	oldKey = "old:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
)

func TestSealAndOpen(t *testing.T) {
	k, err := Parse(newKey + "," + oldKey)
	if err != nil {
		t.Fatal(err)
	}
	a, err := k.Seal("account1", "client_secret", []byte("fictional"))
	if err != nil {
		t.Fatal(err)
	}
	if a.KeyID != "new" {
		t.Fatal("the first key must seal new values")
	}
	b, err := k.Seal("account1", "client_secret", []byte("fictional"))
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Nonce) == string(b.Nonce) {
		t.Fatal("nonce repeated")
	}
	p, err := k.Open("account1", "client_secret", a)
	if err != nil || string(p) != "fictional" {
		t.Fatal("open failed", err)
	}
	for _, v := range [][2]string{{"account2", "client_secret"}, {"account1", "token"}} {
		if _, err := k.Open(v[0], v[1], a); err == nil {
			t.Fatal("wrong associated data accepted")
		}
	}
}

func TestOldAndUnknownKeys(t *testing.T) {
	old, err := Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := old.Seal("account", "field", []byte("fictional"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := Parse(newKey + "," + oldKey)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := keys.Open("account", "field", sealed)
	if err != nil || string(plain) != "fictional" {
		t.Fatalf("open old key: %v", err)
	}
	sealed.KeyID = "unknown"
	if _, err := keys.Open("account", "field", sealed); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestParseRejectsInvalidLists(t *testing.T) {
	const invalidKey = "fake-secret-material!"
	_, encoded, _ := strings.Cut(newKey, ":")
	for _, test := range []struct {
		name string
		list string
	}{
		{"empty", ""},
		{"missing separator", encoded},
		{"missing ID", ":" + encoded},
		{"blank ID", " :" + encoded},
		{"missing key", "new:"},
		{"invalid base64", "new:" + invalidKey},
		{"short key", "new:YQ=="},
		{"duplicate ID", newKey + "," + newKey},
		{"empty entry", newKey + ","},
		{"legacy JSON", `{"active":"new","keys":{"new":"` + encoded + `"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			keys, err := Parse(test.list)
			if err == nil || keys != nil {
				t.Fatal("invalid key list accepted")
			}
			if strings.Contains(err.Error(), invalidKey) || strings.Contains(err.Error(), encoded) {
				t.Fatal("error contains key material")
			}
		})
	}
}

func TestParseTrimsSpaces(t *testing.T) {
	_, encoded, _ := strings.Cut(newKey, ":")
	k, err := Parse(" new : " + encoded + " ,\n" + oldKey + "\n")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := k.Seal("account", "field", []byte("value"))
	if err != nil {
		t.Fatal(err)
	}
	if sealed.KeyID != "new" {
		t.Fatalf("active key = %q", sealed.KeyID)
	}
}
