//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestCheckSaysWhenANewerVersionIsOut(t *testing.T) {
	dir := t.TempDir()
	fakeCLI(t, dir, "claude", `echo "2.1.332 (Claude Code)"`)
	fakeCLI(t, dir, "codex", `echo "codex-cli 0.172.0"`)
	fakeCLI(t, dir, "agy", `echo "1.5.24"`)
	var asked atomic.Int32
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		switch {
		case r.URL.Path == "/@anthropic-ai/claude-code/latest":
			w.Write([]byte(`{"version":"2.1.340"}`))
		case r.URL.Path == "/@openai/codex/latest":
			w.Write([]byte(`{"version":"0.172.0"}`))
		case strings.HasPrefix(r.URL.Path, "/manifests/") && strings.HasSuffix(r.URL.Path, ".json"):
			w.Write([]byte(`{"version":"1.5.25","url":"https://example.invalid/unused"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer registry.Close()
	s := &Service{Env: func() []string { return []string{"PATH=" + dir + ":/usr/bin:/bin"} }, Registry: registry.URL, AntigravityManifests: registry.URL + "/manifests"}
	got := s.Check(context.Background())
	if len(got) != 3 || got[0] != (Status{Tool: "claude", Current: "2.1.332", Latest: "2.1.340", Available: true}) || got[1] != (Status{Tool: "codex", Current: "0.172.0", Latest: "0.172.0"}) || got[2] != (Status{Tool: "antigravity", Current: "1.5.24", Latest: "1.5.25", Available: true}) {
		t.Fatalf("check: %+v", got)
	}
	// Asked again soon after, the registry is not.
	s.Check(context.Background())
	if asked.Load() != 3 {
		t.Fatalf("the registry was asked %d times", asked.Load())
	}
	// With the registry out of reach nothing is claimed either way.
	off := &Service{Env: s.Env, Registry: "http://127.0.0.1:1", AntigravityManifests: "http://127.0.0.1:1"}
	if got := off.Check(context.Background()); len(got) != 3 || got[0].Latest != "" || got[0].Available || got[2].Latest != "" || got[2].Available {
		t.Fatalf("offline: %+v", got)
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.1.340", "2.1.332", true}, {"2.1.332", "2.1.332", false}, {"0.172.0", "0.173.0", false}, {"1.0.0", "0.99.9", true}, {"2.2", "2.1.9", true}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%s, %s) != %v", c.a, c.b, c.want)
		}
	}
}

func TestAntigravityUpdatesAgyAndRefreshesHostInfo(t *testing.T) {
	dir := t.TempDir()
	fakeCLI(t, dir, "agy", `case "$1" in
	  --version) if test -f "$HOME/upgraded"; then echo 1.5.25; else echo 1.5.24; fi ;;
	  update) : > "$HOME/upgraded" ;;
	  *) exit 2 ;;
	esac`)
	var executable, version string
	s := Service{
		Env:     func() []string { return []string{"PATH=" + dir, "HOME=" + dir} },
		Refresh: func(name, v string) { executable, version = name, v },
	}
	res, err := s.Update(context.Background(), "antigravity")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Before != "1.5.24" || res.After != "1.5.25" || res.Tool != "antigravity" || executable != "agy" || version != res.After {
		t.Fatalf("update %+v, refreshed %q at %q", res, executable, version)
	}
}

// Grok's newest version comes from the CLI's own check: there is no registry to ask.
func TestGrokChecksAndUpdatesItself(t *testing.T) {
	dir := t.TempDir()
	fakeCLI(t, dir, "grok", `installed=2.0.15; if test -f "$HOME/upgraded"; then installed=2.0.16; fi
	case "$*" in
	  --version) echo "grok $installed (f5c6f2a85b5a, public 1.0.106) [unified]" ;;
	  "update --check --json") echo "{\"currentVersion\":\"$installed\",\"installedVersion\":\"$installed\",\"latestVersion\":\"2.0.16\",\"updateAvailable\":true}" ;;
	  update) : > "$HOME/upgraded" ;;
	  *) exit 2 ;;
	esac`)
	var executable, version string
	s := Service{
		Env:      func() []string { return []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir} },
		Registry: "http://127.0.0.1:1", AntigravityManifests: "http://127.0.0.1:1",
		Refresh: func(name, v string) { executable, version = name, v },
	}
	if got := s.Check(context.Background()); len(got) != 1 || got[0] != (Status{Tool: "grok", Current: "2.0.15", Latest: "2.0.16", Available: true}) {
		t.Fatalf("check: %+v", got)
	}
	res, err := s.Update(context.Background(), "grok")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Before != "2.0.15" || res.After != "2.0.16" || executable != "grok" || version != res.After {
		t.Fatalf("update %+v, refreshed %q at %q", res, executable, version)
	}
	if got := s.Check(context.Background()); len(got) != 1 || got[0].Available {
		t.Fatalf("after the update: %+v", got)
	}
}

func TestOpenCodeChecksPackageAndRunsUpgrade(t *testing.T) {
	dir := t.TempDir()
	fakeCLI(t, dir, "opencode", `case "$*" in
 --version) if test -f "$HOME/upgraded"; then echo 1.19.7; else echo 1.19.6; fi ;;
 upgrade) : > "$HOME/upgraded" ;;
 *) exit 2 ;;
 esac`)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/opencode-ai/latest" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"version":"1.19.7"}`))
	}))
	defer registry.Close()
	s := Service{Env: func() []string { return []string{"HOME=" + dir, "PATH=" + dir} }, Registry: registry.URL}
	ctx := context.Background()
	if got := s.Check(ctx); len(got) != 1 || got[0] != (Status{Tool: "opencode", Current: "1.19.6", Latest: "1.19.7", Available: true}) {
		t.Fatalf("installed: %+v", got)
	}
	if got, err := s.Update(ctx, "opencode"); err != nil || !got.Changed || got.After != "1.19.7" {
		t.Fatalf("upgrade: %+v %v", got, err)
	}
	if got := s.Check(ctx); len(got) != 1 || got[0].Available {
		t.Fatalf("after upgrade: %+v", got)
	}
}

func TestPiChecksPackageAndRunsUpdate(t *testing.T) {
	dir := t.TempDir()
	fakeCLI(t, dir, "pi", `case "$*" in
 --version) if test -f "$HOME/updated"; then echo 1.9.1; else echo 1.9.0; fi ;;
 update) : > "$HOME/updated" ;;
 *) exit 2 ;;
 esac`)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/@earendil-works/pi-coding-agent/latest" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"version":"1.9.1"}`))
	}))
	defer registry.Close()
	s := Service{Env: func() []string { return []string{"HOME=" + dir, "PATH=" + dir} }, Registry: registry.URL}
	ctx := context.Background()
	if got := s.Check(ctx); len(got) != 1 || got[0] != (Status{Tool: "pi", Current: "1.9.0", Latest: "1.9.1", Available: true}) {
		t.Fatalf("installed: %+v", got)
	}
	if got, err := s.Update(ctx, "pi"); err != nil || !got.Changed || got.After != "1.9.1" {
		t.Fatalf("update: %+v %v", got, err)
	}
	if got := s.Check(ctx); len(got) != 1 || got[0].Available {
		t.Fatalf("after update: %+v", got)
	}
}
