//go:build windows

package process

import (
	"syscall"

	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The names process.kill accepts, with their Linux numbers so a number means the same on every
// machine. Windows has no signals to deliver: see signalGroup.
var signals = map[string]syscall.Signal{
	"HUP": syscall.SIGHUP, "INT": syscall.SIGINT, "QUIT": syscall.SIGQUIT, "KILL": syscall.SIGKILL,
	"TERM": syscall.SIGTERM, "USR1": syscall.Signal(10), "USR2": syscall.Signal(12), "STOP": syscall.Signal(19),
	"CONT": syscall.Signal(18), "WINCH": syscall.Signal(28),
}

// signalGroup ends the job pid leads for a signal whose default is to end the process (HUP, INT,
// QUIT, KILL, TERM): Windows can only terminate a process that has no console of the agent's to
// send an event to. Any other signal is refused rather than ignored. A terminal's size is set
// with process.resize, not WINCH.
func signalGroup(pid int, sig syscall.Signal) error {
	switch sig {
	case syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGKILL, syscall.SIGTERM:
		if err := procgroup.Kill(pid); err != nil && procgroup.Alive(pid) {
			return wire.Errorf(wire.CodeAgentError, "kill failed: %v", err)
		}
		return nil
	}
	return wire.Errorf(wire.CodeBadParams, "signal %s is not supported on Windows: only HUP, INT, QUIT, TERM and KILL, which end the process", signalName(sig))
}

// groupLeft is always false: ending a process ends its whole job, so nothing outlives it.
func groupLeft(int) bool { return false }
