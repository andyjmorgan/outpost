package install

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

func TestRemoveBinaries(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "outpost-host")
	for _, name := range []string{
		"outpost-host",
		"outpost-host.prev",
		".outpost-host.new",
		".outpost-host.new-123",
		".outpost-host.old-9",
		"other",
		"outpost-host.bak",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := RemoveBinaries([]string{bin, filepath.Join(dir, "other"), filepath.Join(dir, "no-such", "outpost-host")})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"outpost-host", "outpost-host.prev", ".outpost-host.new", ".outpost-host.new-123", ".outpost-host.old-9"} {
		if _, statErr := os.Lstat(filepath.Join(dir, name)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("%s still present: %v", name, statErr)
		}
	}
	for _, name := range []string{"other", "outpost-host.bak"} {
		if _, statErr := os.Lstat(filepath.Join(dir, name)); statErr != nil {
			t.Errorf("%s: %v", name, statErr)
		}
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, bin) || !strings.Contains(joined, update.PrevPath(bin)) || strings.Contains(joined, "other") {
		t.Fatalf("notes %q", joined)
	}
}

func TestBinaryPaths(t *testing.T) {
	home := t.TempDir()
	switch runtime.GOOS {
	case "linux":
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	case "windows":
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	}
	bin := filepath.Join(home, "custom", agentFileName())
	if _, err := Install(Spec{Binary: bin, Home: home}, false, func(string, ...string) (string, error) {
		t.Fatal("the service manager was called")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	got := BinaryPaths(home, []string{bin, filepath.Join(home, "bash")})
	dir, ok := agentDir(home)
	if !ok {
		t.Fatal("no install directory")
	}
	std := filepath.Join(dir, agentFileName())
	seen := map[string]int{}
	for _, path := range got {
		seen[path]++
	}
	if seen[bin] != 2 || seen[std] != 1 || seen[filepath.Join(home, "bash")] != 1 {
		t.Fatalf("BinaryPaths = %q", got)
	}
	removed, err := RemoveBinaries(got)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(removed, "\n")
	if strings.Contains(joined, "bash") {
		t.Fatalf("removed %q", joined)
	}
}

func TestServiceBinaryIgnoresAnotherProgram(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip(runtime.GOOS)
	}
	home := t.TempDir()
	switch runtime.GOOS {
	case "linux":
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	case "windows":
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	}
	other := "/bin/sh"
	if runtime.GOOS == "windows" {
		other = `C:\Windows\System32\cmd.exe`
	}
	if _, err := Install(Spec{Binary: other, Home: home}, false, func(string, ...string) (string, error) {
		t.Fatal("the service manager was called")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	if bin, ok := serviceBinary(home); ok {
		t.Fatalf("service binary %s", bin)
	}
}

func TestParseServiceBinary(t *testing.T) {
	linuxBin := `/home/u/My Programs/outpost-host`
	linux := SystemdUnitText(Spec{Binary: linuxBin + `\x"y%z`, Env: map[string]string{"OUTPOST_CONTROL_PLANE": "https://x/%y"}})
	if got, ok := parseServiceBinary("linux", linux); !ok || got != linuxBin+`\x"y%z` {
		t.Fatalf("systemd binary %q, %v", got, ok)
	}
	macBin := `/Users/u/My Programs/a&b<c/outpost-host`
	mac := LaunchdPlistText(Spec{Binary: macBin}, "/Users/u/Library/Logs/outpost-host.log")
	if got, ok := parseServiceBinary("darwin", mac); !ok || got != macBin {
		t.Fatalf("launchd binary %q, %v", got, ok)
	}
	winBin := `C:\Program Files\A"B\outpost-host.exe`
	win := TaskXMLText(Spec{Binary: winBin, Env: map[string]string{"OUTPOST_CONTROL_PLANE": "https://x/?a=1&b=2"}}, `DOMAIN\user`, `C:\Users\a\outpost-host.log`)
	if got, ok := parseServiceBinary("windows", fileText(utf16File(win))); !ok || got != winBin {
		t.Fatalf("task binary %q, %v", got, ok)
	}
}
