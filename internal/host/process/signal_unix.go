//go:build unix

package process

import (
	"errors"
	"syscall"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

var signals = map[string]syscall.Signal{
	"HUP": syscall.SIGHUP, "INT": syscall.SIGINT, "QUIT": syscall.SIGQUIT, "KILL": syscall.SIGKILL,
	"TERM": syscall.SIGTERM, "USR1": syscall.SIGUSR1, "USR2": syscall.SIGUSR2, "STOP": syscall.SIGSTOP,
	"CONT": syscall.SIGCONT, "WINCH": syscall.SIGWINCH,
}

// signalGroup signals the group pid leads.
func signalGroup(pid int, sig syscall.Signal) error {
	if err := syscall.Kill(-pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		// Not a group leader after all (it changed its group): signal the process itself.
		if err2 := syscall.Kill(pid, sig); err2 != nil && !errors.Is(err2, syscall.ESRCH) {
			return wire.Errorf(wire.CodeAgentError, "kill failed: %v", err2)
		}
	}
	return nil
}

// groupLeft reports whether anything is left of the group pid led: what it started may outlive
// it. (A zombie counts until it is reaped, which the wait on the leader does.)
func groupLeft(pid int) bool { return syscall.Kill(-pid, 0) == nil }
