// Package profiles identifies a CLI sign-in by its harness and its local configuration directory.
package profiles

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Ref with an empty Name uses the host's ordinary login environment.
type Ref struct{ Harness, Name string }

// List returns named configuration directories explicitly registered on this host.
// Names come from the directory listing; a client selects one of them by exact name.
func List(stateDir, harness string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(stateDir, "profiles", harness))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// Environment binds both catalog probes and session processes to the named CLI home.
func (p Ref) Environment(stateDir string, base func() []string) func() []string {
	variable := "CLAUDE_CONFIG_DIR"
	if p.Harness == "codex" {
		variable = "CODEX_HOME"
	}
	dir := filepath.Join(stateDir, "profiles", p.Harness, p.Name)
	return func() []string {
		var env []string
		for _, pair := range base() {
			name, _, _ := strings.Cut(pair, "=")
			if name == variable {
				continue
			}
			if p.Harness == "codex" && (name == "CODEX_API_KEY" || name == "OPENAI_API_KEY" || name == "CODEX_ACCESS_TOKEN" || name == "CODEX_SQLITE_HOME") {
				continue
			}
			env = append(env, pair)
		}
		return append(env, variable+"="+dir)
	}
}
