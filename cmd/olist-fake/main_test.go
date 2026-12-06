package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSandboxStartRejectsOtherUpstreams(t *testing.T) {
	for _, setting := range []struct{ name, value string }{
		{"GATEWAY_API_URL", "https://example.invalid"},
		{"GATEWAY_TOKEN_URL", "http://127.0.0.1.example.invalid/oauth/token"},
		{"GATEWAY_API_URL", "http://127.0.0.1:8788@external.example.invalid/public-api/v3"},
		{"GATEWAY_TOKEN_URL", "http://127.0.0.1:8787/oauth/token"},
	} {
		t.Run(setting.name+setting.value, func(t *testing.T) {
			command := exec.CommandContext(t.Context(), "/bin/sh", "../../scripts/sandbox-up")
			// The guard runs before it needs the contract or a container engine.
			command.Env = []string{"PATH=/usr/bin:/bin", setting.name + "=" + setting.value}
			output, err := command.CombinedOutput()
			if err == nil || !strings.Contains(string(output), setting.name+" must point to the sandbox fake") {
				t.Fatalf("upstream guard did not reject the URL: %s", output)
			}
		})
	}
}
