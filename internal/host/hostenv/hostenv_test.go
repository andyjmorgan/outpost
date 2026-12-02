package hostenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Debian's ~/.bashrc returns early unless the shell is interactive; PATH set after that line
// (nvm, npm prefixes, many installers) must still reach the agent.
func TestLoginShellEnvReadsInteractiveBashrc(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".profile", `[ -n "$BASH_VERSION" ] && [ -f "$HOME/.bashrc" ] && . "$HOME/.bashrc"`+"\n")
	write(".bashrc", "case $- in *i*) ;; *) return;; esac\necho welcome\nexport PATH=\"$PATH:/from-bashrc\"\n")
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	path := Get(loginShellEnv(), "PATH")
	if !strings.Contains(path, "/from-bashrc") {
		t.Fatalf("PATH = %q, want the entry ~/.bashrc adds for an interactive shell", path)
	}
}

// A .bashrc that replaces the shell, so env never runs interactively, still gets the login PATH.
func TestLoginShellEnvFallsBackWhenInteractiveGivesNothing(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".profile", "export PATH=\"$PATH:/from-profile\"\n"+`[ -f "$HOME/.bashrc" ] && . "$HOME/.bashrc"`+"\n")
	write(".bashrc", "case $- in *i*) exec /bin/sh </dev/null;; esac\n")
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	if path := Get(loginShellEnv(), "PATH"); !strings.Contains(path, "/from-profile") {
		t.Fatalf("PATH = %q, want the login shell's", path)
	}
}

// A profile that leaves a background job holding stdout still gives its environment.
func TestLoginShellEnvSurvivesBackgroundChild(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("export PATH=\"$PATH:/from-profile\"\nsleep 4 &\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	if path := Get(loginShellEnv(), "PATH"); !strings.Contains(path, "/from-profile") {
		t.Fatalf("PATH = %q, want the profile's", path)
	}
}
