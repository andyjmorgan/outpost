//go:build windows

package openurl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On Windows BROWSER names a program, the agent's own executable, and no batch file is left in
// its directory: a URL never passes through cmd.exe, where an `&` would start another command.
func TestBrowserIsAProgramNotABatchFile(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A short directory: the service listens on a socket in it, and a socket's path is short.
	tmp, err := os.MkdirTemp("", "ou")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	dir := filepath.Join(tmp, "open-url")
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	// What an earlier version left there.
	if err := os.WriteFile(filepath.Join(bin, "outpost-browser.cmd"), []byte("@echo off\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Service{Dir: dir, Binary: self}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if got := s.BrowserPath(); filepath.Base(got) != shimName || !strings.EqualFold(filepath.Ext(got), ".exe") {
		t.Fatalf("BROWSER names %s", got)
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if ext := strings.ToLower(filepath.Ext(e.Name())); ext == ".cmd" || ext == ".bat" {
			t.Fatalf("a batch file is in BROWSER's directory: %s", e.Name())
		}
	}
	a, errA := os.Stat(self)
	b, errB := os.Stat(s.BrowserPath())
	if errA != nil || errB != nil || (!os.SameFile(a, b) && a.Size() != b.Size()) {
		t.Fatalf("the shim is not the agent's executable: %v, %v", errA, errB)
	}
	if len(scripts(self)) != 0 {
		t.Fatal("a script is still written on Windows")
	}
	if args, ok := shimArgs(s.BrowserPath(), []string{"https://example.com/a?b=1&c=2"}); !ok || args[len(args)-1] != "https://example.com/a?b=1&c=2" {
		t.Fatalf("started under the shim's name: %v %q", ok, args)
	}
}
