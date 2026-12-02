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
