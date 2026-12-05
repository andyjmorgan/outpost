//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// envServiceHost names the console host the service's task started the agent under, for an agent
// that a restart started (restartInto): its own parent is the agent it replaced.
const envServiceHost = "OUTPOST_HOST_SERVICE_HOST"

// watchServiceHost calls stop when the console host this agent runs under as a service exits.
//
// The scheduled task's process is `conhost.exe --headless`, and ending the task (schtasks /End,
// which install, uninstall, `update` and a logoff all come to) terminates that process and
// nothing else. Windows does not then tell the console's programs it has closed, so without this
// the agent would run on, out of the task's sight, and the next start of the task would put a
// second agent on the same machine. An agent run from a terminal has no console host for a
// parent and is not watched: closing the terminal reaches it as SIGTERM.
func watchServiceHost(stop func()) {
	pid, _ := strconv.Atoi(os.Getenv(envServiceHost))
	if pid <= 0 {
		pid = os.Getppid()
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if os.Getenv(envServiceHost) != "" {
			// The console host went while the agent was restarting: the task has ended.
			log.Printf("the service's console host (process %d) is gone: stopping", pid)
			stop()
		}
		return
	}
	if !isConhost(h) {
		windows.CloseHandle(h)
		os.Unsetenv(envServiceHost)
		return
	}
	os.Setenv(envServiceHost, strconv.Itoa(pid))
	go func() {
		defer windows.CloseHandle(h)
		if _, err := windows.WaitForSingleObject(h, windows.INFINITE); err != nil {
			return
		}
		log.Printf("the service's console host (process %d) exited: stopping", pid)
		stop()
	}()
}

// isConhost reports whether the process is the console host.
func isConhost(h windows.Handle) bool {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return false
	}
	return strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:n])), "conhost.exe")
}
