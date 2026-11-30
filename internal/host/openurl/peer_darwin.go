//go:build darwin

package openurl

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// peerPID is the connecting process's pid, from the kernel (LOCAL_PEERPID).
func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var pidErr error
	if err := raw.Control(func(fd uintptr) {
		pid, pidErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0, err
	}
	return pid, pidErr
}

// procParent reads a process's parent pid and start time (kern.proc.pid).
func procParent(pid int) (int, uint64, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, 0, err
	}
	if kp.Proc.P_pid != int32(pid) {
		return 0, 0, errors.New("no such process")
	}
	start := uint64(kp.Proc.P_starttime.Sec)*1_000_000 + uint64(kp.Proc.P_starttime.Usec)
	return int(kp.Eproc.Ppid), start, nil
}

// FindByEnv is not available on macOS (another process's environment is not readable): a
// detached Codex daemon's links are refused there.
func FindByEnv(string, string) []int { return nil }
