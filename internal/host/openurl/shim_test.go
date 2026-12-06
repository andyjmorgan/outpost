package openurl

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The agent started under the BROWSER shim's name acts as open-url for every argument, each a
// URL as it was given: an `&` is part of it, nothing after the name is read as a flag, and
// quotes a caller left around it are taken off. Under any other name it is the agent.
func TestTheShimsNameMakesTheAgentOpenURLs(t *testing.T) {
	const link = "https://example.com/authorize?client_id=a&redirect_uri=http://localhost:4567/cb&state=x&calc.exe"
	for _, exe := range []string{`C:\Users\me\AppData\Local\outpost-host\open-url\bin\outpost-browser.exe`,
		`C:/state/open-url/bin/OUTPOST-BROWSER.EXE`, `outpost-browser.exe`} {
		args, ok := shimArgs(exe, []string{link, `"` + link + `"`, "--source=xdg-open", "-h"})
		if !ok || !slices.Equal(args, []string{"--source", SourceBrowser, "--", link, link, "--source=xdg-open", "-h"}) {
			t.Fatalf("%s: %v %q", exe, ok, args)
		}
	}
	for _, exe := range []string{`C:\Program Files\Outpost\outpost-host.exe`, `/usr/local/bin/outpost-host`, `C:\x\outpost-browser.exe.old`,
		`C:\x\not-outpost-browser.exe`, `C:\outpost-browser.exe\outpost-host.exe`, ""} {
		if args, ok := shimArgs(exe, []string{link}); ok {
			t.Fatalf("%q was taken for the shim: %q", exe, args)
		}
	}
	// What the helper then sends is the link, whole, and nothing in it is an option of its own.
	var stderr bytes.Buffer
	args, _ := shimArgs("outpost-browser.exe", []string{link, "-h"})
	if code := RunHelper(args, func(string) string { return "" }, &stderr); code != 1 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if out := stderr.String(); !strings.Contains(out, "  "+link+"\n") || !strings.Contains(out, "  -h\n") || strings.Contains(out, "Usage") {
		t.Fatalf("the helper read %q", out)
	}
}

// The shim is the agent's executable itself: the same file where a hard link can be made, and
// replaced when the agent's executable is (an update), so it is never last version's helper.
func TestTheShimIsTheAgentsExecutable(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "outpost-host")
	shim := filepath.Join(dir, "bin", shimName)
	if err := os.Mkdir(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	same := func(what string) {
		t.Helper()
		a, errA := os.Stat(binary)
		b, errB := os.Stat(shim)
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Fatalf("%s: the shim is not the agent's executable (%v, %v)", what, errA, errB)
		}
		if left, _ := filepath.Glob(shim + ".*"); len(left) != 0 {
			t.Fatalf("%s: left behind %q", what, left)
		}
	}
	if err := place(binary, shim); err == nil {
		t.Fatal("a shim was made of an executable that is not there")
	}
	if err := os.WriteFile(binary, []byte("version one"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"first start", "second start"} {
		if err := place(binary, shim); err != nil {
			t.Fatal(err)
		}
		same(what)
	}
	// An update puts a new file where the executable was; the old one lives on under the shim's
	// name until the next start.
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("version two"), 0o755); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(shim); string(data) != "version one" {
		t.Fatalf("before the restart the shim holds %q", data)
	}
	if err := place(binary, shim); err != nil {
		t.Fatal(err)
	}
	same("after an update")
	if data, _ := os.ReadFile(shim); string(data) != "version two" {
		t.Fatalf("the shim holds %q", data)
	}
	// Where no link can be made, a copy with the same content that can be run. It is known for
	// a copy of this executable by its size and time, and for a stale one when either differs.
	copied := filepath.Join(dir, "bin", "copy.exe")
	if err := copyFile(binary, copied, 0o700); err != nil {
		t.Fatal(err)
	}
	want, _ := os.Stat(binary)
	if err := os.Chtimes(copied, want.ModTime(), want.ModTime()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(copied)
	runs := st != nil && (runtime.GOOS == "windows" || st.Mode().Perm()&0o100 != 0) // Windows keeps no such bit
	if data, _ := os.ReadFile(copied); err != nil || string(data) != "version two" || !runs || !isCopy(want, st) {
		t.Fatalf("the copy: %q, %v, %v", data, st, err)
	}
	if err := os.WriteFile(binary, []byte("version three"), 0o755); err != nil {
		t.Fatal(err)
	}
	if want, _ = os.Stat(binary); isCopy(want, st) {
		t.Fatal("a copy of the last version is taken for this one's")
	}
}
