//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// envPredecessor names the agent a restart replaces, for the new one to wait out.
const envPredecessor = "OUTPOST_HOST_RESTARTED_FROM"

// restartInto starts the binary now at bin (a new version, or the previous one put back) with
// this process's arguments, and exits. Windows cannot replace a running process's image as exec
// does, so the new agent is a new process. It shares this one's console (the service's headless
// one, or the terminal of a run in the foreground) and stays in the scheduled task, so ending the
// task still ends it; it waits for this process to be gone before it opens its sockets
// (awaitPredecessor). If starting fails, the error makes the process exit non-zero.
func restartInto(bin string) error {
	log.Printf("restarting into the binary at %s", bin)
	cmd := exec.Command(bin, os.Args[1:]...)
	cmd.Env = append(os.Environ(), envPredecessor+"="+strconv.Itoa(os.Getpid()))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if !hasConsole() {
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("restarting into %s: %w", bin, err)
	}
	_ = cmd.Process.Release()
	os.Exit(0)
	return nil
}

// awaitPredecessor waits, for up to half a minute, for the agent that restarted into this one to
// exit: until it has, it still holds outpost-local's socket.
func awaitPredecessor() {
	pid, err := strconv.Atoi(os.Getenv(envPredecessor))
	os.Unsetenv(envPredecessor)
	if err != nil || pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32((30 * time.Second).Milliseconds()))
}

var procGetConsoleProcessList = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// hasConsole reports whether this process is attached to a console.
func hasConsole() bool {
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n > 0
}
