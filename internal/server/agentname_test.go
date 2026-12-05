package server

import "testing"

func TestAgentBinaryNames(t *testing.T) {
	for name, want := range map[string]string{
		"outpost-host-linux-amd64":       "linux/amd64",
		"outpost-host-darwin-arm64":      "darwin/arm64",
		"outpost-host-windows-amd64.exe": "windows/amd64",
		"outpost-host-windows-arm64.exe": "windows/arm64",
		"outpost-host-windows-amd64":     "",
		"outpost-host-linux-amd64.exe":   "",
		"outpost-host-plan9-amd64":       "",
		"SHA256SUMS":                     "",
	} {
		goos, goarch, ok := agentBinary(name)
		got := ""
		if ok {
			got = goos + "/" + goarch
		}
		if got != want {
			t.Errorf("agentBinary(%q) = %q, want %q", name, got, want)
		}
	}
}
