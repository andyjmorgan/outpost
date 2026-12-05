//go:build unix

package procgroup

import (
	"errors"
	"os/exec"
	"syscall"
)

func attr(cmd *exec.Cmd) *syscall.SysProcAttr {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	return cmd.SysProcAttr
}

// Own makes cmd lead a process group of its own when it starts. Call it before Start.
func Own(cmd *exec.Cmd) { attr(cmd).Setpgid = true }

// OwnSession makes cmd lead a session of its own when it starts: a process group, and no
// controlling terminal (what outlives the agent's own group). Call it before Start.
func OwnSession(cmd *exec.Cmd) { attr(cmd).Setsid = true }

// Started is called once cmd has started. On Unix the group already exists: nothing to do.
func Started(*exec.Cmd) {}

// Stop asks the group pid leads to end (SIGTERM).
func Stop(pid int) error { return syscall.Kill(-pid, syscall.SIGTERM) }

// Kill ends the group pid leads at once (SIGKILL).
func Kill(pid int) error { return syscall.Kill(-pid, syscall.SIGKILL) }

// Alive reports whether a process with this pid exists (one of another user's counts).
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
