package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/server"
)

func TestAgentReleaseCommand(t *testing.T) {
	store := &server.MemoryStore{}
	ctx := context.Background()
	store.Enrol(ctx, server.Device{ID: "dev-1", Owner: "alice", Name: "easternkingdoms"})
	openVersions = func(context.Context) (versionStore, func(), error) { return store, func() {}, nil }
	checked := map[string]bool{"v0.1.2": true, "v0.1.3": true}
	checkRelease = func(_ context.Context, base, version string) (server.AgentRelease, error) {
		if base != "https://releases.example" || !checked[version] {
			return server.AgentRelease{}, errors.New("signature does not verify")
		}
		return server.AgentRelease{Version: version, Assets: make([]server.AgentAsset, 4)}, nil
	}
	t.Setenv(EnvAgentReleasesURL, "https://releases.example")
	run := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := agentReleaseCmd(args, &out, &errOut)
		return code, out.String() + errOut.String()
	}
	if code, out := run("set", "v0.1.9"); code != 1 || !strings.Contains(out, "refusing v0.1.9") {
		t.Fatalf("a release that doesn't check out: %d %s", code, out)
	}
	if v, _ := store.AgentTarget(ctx); v != "" {
		t.Fatalf("stored %q after a failed check", v)
	}
	if code, out := run("set", "v0.1.2"); code != 0 {
		t.Fatalf("set: %d %s", code, out)
	}
	if code, out := run("pin", "easternkingdoms", "v0.1.3"); code != 0 || !strings.Contains(out, "dev-1 is now offered v0.1.3") {
		t.Fatalf("pin by name: %d %s", code, out)
	}
	if code, out := run(); code != 0 || !strings.Contains(out, "target: v0.1.2") || !strings.Contains(out, "pin: dev-1 (easternkingdoms): v0.1.3") {
		t.Fatalf("show: %d %s", code, out)
	}
	if code, out := run("pin", "nowhere", "v0.1.3"); code != 1 {
		t.Fatalf("pinning an unknown machine: %d %s", code, out)
	}
	if code, _ := run("unpin", "dev-1"); code != 0 {
		t.Fatal("unpin")
	}
	if pins, _ := store.AgentPins(ctx); len(pins) != 0 {
		t.Fatalf("pins after unpin: %v", pins)
	}
	// --no-check skips the fetch; a malformed version is still refused.
	if code, out := run("set", "v0.1.9", "--no-check"); code != 0 {
		t.Fatalf("--no-check: %d %s", code, out)
	}
	if code, _ := run("set", "latest", "--no-check"); code != 1 {
		t.Fatal("a target that is not a version")
	}
	if code, _ := run("clear"); code != 0 {
		t.Fatal("clear")
	}
	if v, _ := store.AgentTarget(ctx); v != "" {
		t.Fatalf("cleared, yet %q", v)
	}
	if code, _ := run("frobnicate"); code != 2 {
		t.Fatal("an unknown command is a usage error")
	}
	t.Setenv(EnvAgentReleasesURL, "")
	if code, out := run("set", "v0.1.2"); code != 1 || !strings.Contains(out, "--no-check") {
		t.Fatalf("no releases URL: %d %s", code, out)
	}
}
