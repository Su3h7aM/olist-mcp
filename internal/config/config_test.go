package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSecret(t *testing.T) {
	const name = "TEST_GATEWAY_SECRET"
	const fileName = name + "_FILE"
	const secret = "fake-secret"
	path := secretFile(t, "  "+secret+"\r\n")
	emptyPath := secretFile(t, " \n")
	missingPath := filepath.Join(t.TempDir(), "missing")
	for _, test := range []struct {
		label string
		env   map[string]string
		want  string
		fail  bool
	}{
		{label: "unset"},
		{label: "direct", env: map[string]string{name: secret}, want: secret},
		{label: "file", env: map[string]string{fileName: path}, want: secret},
		{label: "both", env: map[string]string{name: secret, fileName: path}, fail: true},
		{label: "both with an empty value", env: map[string]string{name: "", fileName: path}, fail: true},
		{label: "empty direct", env: map[string]string{name: " "}, fail: true},
		{label: "empty file", env: map[string]string{fileName: emptyPath}, fail: true},
		{label: "missing file", env: map[string]string{fileName: missingPath}, fail: true},
		{label: "empty file name", env: map[string]string{fileName: ""}, fail: true},
	} {
		t.Run(test.label, func(t *testing.T) {
			unsetForTest(t, name)
			unsetForTest(t, fileName)
			for name, value := range test.env {
				t.Setenv(name, value)
			}
			got, err := readSecret(name)
			if (err != nil) != test.fail || got != test.want {
				t.Fatal("unexpected secret or error")
			}
			if err != nil && (!strings.Contains(err.Error(), name) || strings.Contains(err.Error(), secret)) {
				t.Fatal("error must name the variable and omit the secret")
			}
		})
	}
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func unsetForTest(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}
