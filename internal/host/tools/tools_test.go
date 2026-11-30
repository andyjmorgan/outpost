package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stand-in CLI: `--version` prints the version in a file, `update` writes a newer one.
func fakeCLI(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRunsTheToolsOwnUpdater(t *testing.T) {
	dir := t.TempDir()
	ver := filepath.Join(dir, "version")
	_ = os.WriteFile(ver, []byte("1.0.0"), 0o644)
	fakeCLI(t, dir, "claude", `if [ "$1" = "--version" ]; then echo "$(cat `+ver+`) (Claude Code)"; exit 0; fi
if [ "$1" = "update" ]; then echo "Current version: 1.0.0"; echo 1.1.0 > `+ver+`; echo "Successfully updated to 1.1.0"; exit 0; fi
exit 2`)
	fakeCLI(t, dir, "codex", `if [ "$1" = "--version" ]; then echo "codex-cli 0.5.0"; exit 0; fi
echo "no network"; exit 1`)
	seen := map[string]string{}
	s := &Service{Env: func() []string { return []string{"PATH=" + dir + ":/usr/bin:/bin"} }, Refresh: func(tool, v string) { seen[tool] = v }}

	res, err := s.Update(context.Background(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if res.Before != "1.0.0" || res.After != "1.1.0" || !res.Changed || !strings.Contains(res.Output, "Successfully updated") || seen["claude"] != "1.1.0" {
		t.Fatalf("an update: %+v, told %v", res, seen)
	}
	// Already current: nothing changes, and that is not an error.
	fakeCLI(t, dir, "claude", `if [ "$1" = "--version" ]; then echo "1.1.0 (Claude Code)"; exit 0; fi
echo "Claude Code is up to date (1.1.0)"; exit 0`)
	if res, err = s.Update(context.Background(), "claude"); err != nil || res.Changed || res.After != "1.1.0" {
		t.Fatalf("already current: %+v %v", res, err)
	}
	// An updater that fails says why, in its own words.
	if _, err := s.Update(context.Background(), "codex"); err == nil || !strings.Contains(err.Error(), "no network") {
		t.Fatalf("a failed update: %v", err)
	}
	if _, err := s.Update(context.Background(), "rm"); err == nil {
		t.Fatal("something that is not one of the CLIs was run")
	}
	os.Remove(filepath.Join(dir, "codex"))
	if _, err := s.Update(context.Background(), "codex"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("a CLI that is not there: %v", err)
	}
}
