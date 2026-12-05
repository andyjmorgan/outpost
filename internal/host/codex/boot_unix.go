//go:build unix

package codex

import (
	"context"
	"os/exec"

	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// errNoSharedDaemon is why the shared daemon cannot run here (nil: it can).
var errNoSharedDaemon error

func boot(ctx context.Context, cwd string, env []string) error {
	ctx, cancel := context.WithTimeout(ctx, StepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", CodexPath+" "+BOOT)
	cmd.Dir, cmd.Env = cwd, env
	// The daemon BOOT starts must outlive this exec and the agent's own process group.
	procgroup.OwnSession(cmd)
	var errb tail
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return wire.Errorf(wire.CodeAgentError, "codex boot failed: %v: %s", err, errb.String())
	}
	return nil
}
