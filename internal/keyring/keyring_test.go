package keyring

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSealAndOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte(`{"active":"new","keys":{"new":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","old":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	k, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := k.Seal("account1", "client_secret", []byte("fictional"))
	if err != nil {
		t.Fatal(err)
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
	path := filepath.Join(t.TempDir(), "keys.json")
	oldFile := `{"active":"old","keys":{"old":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="}}`
	if err := os.WriteFile(path, []byte(oldFile), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := old.Seal("account", "field", []byte("fictional"))
	if err != nil {
		t.Fatal(err)
	}
	newFile := `{"active":"new","keys":{"new":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","old":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="}}`
	if err := os.WriteFile(path, []byte(newFile), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := Load(path)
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
