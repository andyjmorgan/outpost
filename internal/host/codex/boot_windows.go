//go:build windows

package codex

import (
	"context"
	"errors"
)

// errNoSharedDaemon is why the shared daemon cannot run here. BOOT is a POSIX shell payload that
// starts the daemon on a unix:// listener under nohup, the way Codex Desktop does over SSH; there
// is no Windows counterpart to run, so only a private app-server (daemon "process") is offered.
var errNoSharedDaemon = errors.New(`the shared Codex daemon is not supported on Windows: attach with daemon "process"`)

func boot(context.Context, string, []string) error { return errNoSharedDaemon }
