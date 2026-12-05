//go:build windows

package terminal

import (
	"os"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// shellArgv is the shell asked for, else PowerShell 7 (pwsh) when it is installed, else Windows
// PowerShell, else %ComSpec% (cmd.exe). Windows shells have no login mode: the profile runs
// anyway. A shell given by name is looked up on PATH.
func shellArgv(shell string, env []string) ([]string, error) {
	if shell != "" {
		path := shell
		if !hostenv.IsPath(shell) {
			path = hostenv.LookPath(env, shell)
		}
		if path == "" {
			return nil, wire.Errorf(wire.CodeBadParams, "shell %s: not found on PATH", shell)
		}
		if _, err := os.Stat(path); err != nil {
			return nil, wire.Errorf(wire.CodeBadParams, "shell %s: %v", shell, err)
		}
		return []string{path}, nil
	}
	for _, name := range []string{"pwsh", "powershell"} {
		if path := hostenv.LookPath(env, name); path != "" {
			return []string{path, "-NoLogo"}, nil
		}
	}
	if comspec := hostenv.Get(env, "ComSpec"); comspec != "" {
		return []string{comspec}, nil
	}
	return nil, wire.Errorf(wire.CodeAgentError, "no shell found: neither PowerShell nor %%ComSpec%% is available")
}
