//go:build unix

package main

import "syscall"

// pidAlive reports whether a process with this id exists. Signal 0 checks without sending.
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
