//go:build windows

package openurl

import (
	"errors"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioAFUnixGetPeerPID is SIO_AF_UNIX_GETPEERPID (_WSAIOR(IOC_VENDOR, 256)): an AF_UNIX socket's
// connecting process, from the kernel (Windows 10 1803 and later).
const sioAFUnixGetPeerPID = 0x58000100

// peerPID is the connecting process's pid, from the kernel (SIO_AF_UNIX_GETPEERPID).
func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid uint32
	var ioErr error
	if err := raw.Control(func(fd uintptr) {
		var n uint32
		ioErr = windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID, nil, 0,
			(*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	}); err != nil {
		return 0, err
	}
	if ioErr != nil {
		return 0, ioErr
	}
	if pid == 0 {
		return 0, errors.New("the kernel did not name the caller")
	}
	return int(pid), nil
}

// procParent reads a process's parent pid (from a process snapshot) and start time (its creation
// time, in 100 ns ticks). Windows keeps a parent's pid after the parent exits, and may give the
// pid to a new process: a "parent" that started after the child is not its parent, and is
// reported as none (0), which ends an ancestry there.
func procParent(pid int) (int, uint64, error) {
	start, err := creation(pid)
	if err != nil {
		return 0, 0, err
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, 0, err
	}
	defer windows.CloseHandle(snap)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if int(entry.ProcessID) != pid {
			continue
		}
		ppid := int(entry.ParentProcessID)
		if pstart, err := creation(ppid); err != nil || pstart > start {
			return 0, start, nil
		}
		return ppid, start, nil
	}
	return 0, 0, errors.New("no such process")
}

// creation is when pid started, in 100 ns ticks since 1601.
func creation(pid int) (uint64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, err
	}
	return uint64(c.HighDateTime)<<32 | uint64(c.LowDateTime), nil
}

// FindByEnv is not available on Windows: another process's environment is not readable without
// reading its memory. Nothing on Windows needs it (the shared Codex daemon, which does, is not
// offered there).
func FindByEnv(string, string) []int { return nil }
