//go:build unix

package main

import (
	"fmt"
	"log"
	"os"
	"syscall"
)

// restartInto replaces this process with the binary now at bin (a new version, or the previous
// one put back). The service manager sees one process that never stopped. If that fails, the
// error makes the process exit non-zero, so the service manager starts the binary itself.
func restartInto(bin string) error {
	log.Printf("restarting into the binary at %s", bin)
	err := syscall.Exec(bin, os.Args, os.Environ())
	return fmt.Errorf("restarting into %s: %w", bin, err)
}

// awaitPredecessor has nothing to wait for on Unix: a restart is the same process.
func awaitPredecessor() {}

// watchServiceHost has nothing to watch on Unix: the service manager signals the agent itself.
func watchServiceHost(stop func()) {}
