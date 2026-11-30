package main

import (
	"net"
	"os/exec"
	"strconv"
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

func TestSandboxStartRejectsDuplicatePorts(t *testing.T) {
	command := exec.CommandContext(t.Context(), "/bin/sh", "../../scripts/sandbox-up")
	command.Env = []string{"PATH=/usr/bin:/bin", "SANDBOX_API_PORT=018787", "SANDBOX_WEB_PORT=18787"}
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Use three distinct host ports") {
		t.Fatalf("port guard did not reject duplicate ports: %s", output)
	}
}

func TestSandboxStartRejectsOccupiedPort(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	command := exec.CommandContext(t.Context(), "/bin/sh", "../../scripts/sandbox-up")
	command.Env = []string{"PATH=/usr/bin:/bin", "SANDBOX_API_PORT=" + port, "SANDBOX_WEB_PORT=1024", "SANDBOX_FAKE_PORT=1025"}
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Host TCP port "+port+" is already in use") {
		t.Fatalf("port guard did not reject an occupied port: %s", output)
	}
}

func TestWritePathParametersFollowTheTemplate(t *testing.T) {
	const template = "/crm/assuntos/{idAssunto}/acoes/{idAcao}"
	const path = "/crm/assuntos/23/acoes/71"
	if pathParameterID(template, path, "idAcao") != 71 || pathParameterID(template, path, "idAssunto") != 23 {
		t.Fatal("nested write arguments do not match the path positions")
	}
}
