package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/filelock"
)

// instanceLockName is the file in the state directory a running agent holds a lock on.
const instanceLockName = "agent.lock"

// instanceHandover is how long a starting agent waits for the one before it to let go: an agent
// that was told to stop is still ending its child processes when the service starts the next.
const instanceHandover = 15 * time.Second

// claimInstance makes this process the one agent of the state directory, or fails: two agents
// on one enrolment each take the machine's place at the relay from the other, over and over, and
// both write the same session state. The lock lasts as long as the process does; the operating
// system lets go of it however the process ends, so there is nothing stale to clean up.
func claimInstance(dir string, wait time.Duration) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, instanceLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		ok, err := filelock.TryLock(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", f.Name(), err)
		}
		if ok {
			return func() { _ = filelock.Unlock(f); f.Close() }, nil
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("another outpost-host is already running for %s: stop it first (`outpost-host status` shows it)", dir)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
