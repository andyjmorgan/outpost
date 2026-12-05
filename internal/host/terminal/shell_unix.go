//go:build unix

package terminal

import (
	"os"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// shellArgv is the login shell: shell, else $SHELL, else /bin/sh, with -l.
func shellArgv(shell string, env []string) ([]string, error) {
	if shell == "" {
		shell = hostenv.Get(env, "SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	if _, err := os.Stat(shell); err != nil {
		return nil, wire.Errorf(wire.CodeBadParams, "shell %s: %v", shell, err)
	}
	return []string{shell, "-l"}, nil
}
