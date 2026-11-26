package admin

import (
	"strings"
	"testing"
)

func TestPasswordPolicyAndHash(t *testing.T) {
	password := []byte("fake test passphrase")
	first, err := passwordHash(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := passwordHash(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(first, string(password)) {
		t.Fatal("expected a salted Argon2id hash")
	}
	if !checkPassword(first, password) || checkPassword(first, []byte("wrong")) || checkPassword("invalid", password) {
		t.Fatal("verification returned the wrong result")
	}
	if _, err := passwordHash([]byte("too short")); err != errPasswordPolicy {
		t.Fatal("accepted a short password")
	}
}
