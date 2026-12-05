//go:build windows

package filelock

import (
	"os"

	"golang.org/x/sys/windows"
)

// The whole file: the largest range LockFileEx takes, from the start.
const whole = ^uint32(0)

// Lock waits for an exclusive lock on f.
func Lock(f *os.File) error {
	var ol windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, whole, whole, &ol)
}

// Unlock releases the lock on f.
func Unlock(f *os.File) error {
	var ol windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, whole, whole, &ol)
}
