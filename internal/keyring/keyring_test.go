package keyring

import (
	"strings"
	"testing"
)

const (
	newKey = "new:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	oldKey = "old:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
)

// sealed parses a key list and seals a fictional value with it.
func sealed(t *testing.T, list, account, field string) (*Keyring, Sealed) {
	t.Helper()
	k, err := Parse(list)
	if err != nil {
		t.Fatal(err)
	}
	value, err := k.Seal(account, field, []byte("fictional"))
	if err != nil {
		t.Fatal(err)
	}
	return k, value
}

func TestSealAndOpen(t *testing.T) {
	k, a := sealed(t, newKey+","+oldKey, "account1", "client_secret")
	if a.KeyID != "new" {
		t.Fatal("the first key must seal new values")
	}
	if _, b := sealed(t, newKey, "account1", "client_secret"); string(a.Nonce) == string(b.Nonce) {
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
	_, value := sealed(t, oldKey, "account", "field")
	keys, _ := sealed(t, newKey+","+oldKey, "account", "field")
	plain, err := keys.Open("account", "field", value)
	if err != nil || string(plain) != "fictional" {
		t.Fatalf("open old key: %v", err)
	}
	value.KeyID = "unknown"
	if _, err := keys.Open("account", "field", value); err == nil {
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
