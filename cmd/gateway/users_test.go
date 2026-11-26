package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
)

func TestReadPasswordPipe(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"plain", "fake pipe passphrase", "fake pipe passphrase"},
		{"lf", "fake pipe passphrase\n", "fake pipe passphrase"},
		{"crlf", "fake pipe passphrase\r\n", "fake pipe passphrase"},
		{"max", strings.Repeat("a", admin.MaxPasswordBytes) + "\r\n", strings.Repeat("a", admin.MaxPasswordBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			got, err := readPassword(strings.NewReader(tc.input), &stderr)
			if err != nil {
				t.Fatalf("readPassword: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %q, want %q", string(got), tc.want)
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected prompt on pipe: %q", stderr.String())
			}
		})
	}

	var stderr bytes.Buffer
	if _, err := readPassword(strings.NewReader(strings.Repeat("a", admin.MaxPasswordBytes+1)+"\n"), &stderr); err == nil {
		t.Fatal("accepted password over MaxPasswordBytes")
	}
}
