package update

import (
	"context"
	"errors"
	"fmt"
	"github.com/andyjmorgan/outpost/internal/host/storeversion"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Rollback.
//
// An update keeps the binary it replaced at PrevPath (outpost-host.prev) and marks the new
// version as pending in update.json. The new version is on probation until it has connected to
// the control plane. It fails probation, and the previous binary is put back, when
//
//   - it starts more than MaxStarts times without connecting (it keeps crashing: the service
//     manager restarts it each time), or
//   - it has not connected within HealthWindow of starting.
//
// Putting it back needs nothing from the network. The version that was taken out is then held
// back: the updater does not install it again, only a newer one (or `outpost-host update`).

// Probation defaults.
const (
	DefaultMaxStarts    = 3
	DefaultHealthWindow = 5 * time.Minute
)

// Rollback puts PrevPath(binary) back in place of binary and records why. from is the version
// being taken out. It returns the version put back. probe is RunVersion when nil.
func Rollback(ctx context.Context, stateDir, binary, from, reason string, probe func(context.Context, string) (string, error)) (string, error) {
	if probe == nil {
		probe = RunVersion
	}
	if stateDir != "" {
		unlock, err := lockInstall(stateDir)
		if err != nil {
			return "", err
		}
		defer unlock()
	}
	prev := PrevPath(binary)
	if _, err := os.Stat(prev); err != nil {
		return "", fmt.Errorf("%w to go back to at %s", ErrNoPrevious, prev)
	}
	v, err := storeversion.Read(filepath.Join(stateDir, "sessions.db"))
	if err != nil {
		return "", err
	}
	if v > 1 {
		supported, err := storeversion.Probe(ctx, prev)
		if err != nil {
			return "", fmt.Errorf("cannot verify previous host store compatibility: %w", err)
		}
		if err := storeversion.Check(v, supported); err != nil {
			return "", err
		}
	}
	back, err := probe(ctx, prev)
	if err != nil {
		return "", fmt.Errorf("the previous binary at %s does not run: %w", prev, err)
	}
	if back == from {
		return "", fmt.Errorf("the previous binary is %s too: nothing to go back to", back)
	}
	dir := filepath.Dir(binary)
	tmp, err := os.CreateTemp(dir, ".outpost-host.new-*"+exeSuffix)
	if err != nil {
		return "", fmt.Errorf("cannot write beside %s: %w", binary, err)
	}
	name := tmp.Name()
	tmp.Close()
	_ = os.Remove(name)
	if err := copyFile(prev, name); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	// The decision is recorded before the binary changes, so the version taken out is held back
	// even if the process dies right after: otherwise the updater would install it again.
	if stateDir != "" {
		if err := ChangeState(stateDir, func(s *State) {
			s.RolledBack, s.RolledBackTo, s.RolledBackAt, s.RollbackReason = from, back, time.Now().UTC(), reason
		}); err != nil {
			_ = os.Remove(name)
			return "", fmt.Errorf("recording the rollback: %w", err)
		}
	}
	if err := replaceBinary(name, binary); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	syncDir(dir)
	if stateDir != "" {
		// Best effort: a start of the version put back ends the probation of the other anyway.
		_ = ChangeState(stateDir, func(s *State) {
			s.Current, s.Pending, s.Result, s.Error = back, nil, ResultRolledBack, ""
		})
	}
	return back, nil
}

// Guard keeps a freshly installed version on probation. `outpost-host run` calls Start first
// thing, Healthy once it has connected, and Fail when HealthWindow passes without that.
type Guard struct {
	StateDir, Binary, Current string
	// MaxStarts is DefaultMaxStarts when zero.
	MaxStarts int
	// Probe is RunVersion when nil.
	Probe func(context.Context, string) (string, error)
	Logf  func(format string, args ...any)

	mu       sync.Mutex
	watching bool
}

func (g *Guard) logf(format string, args ...any) {
	if g.Logf != nil {
		g.Logf(format, args...)
	}
}

// Start counts this start against a pending update. It returns true when it has put the
// previous binary back: the caller should restart into it.
func (g *Guard) Start() (restored bool) {
	if g.StateDir == "" || g.Binary == "" {
		return false
	}
	var p *Pending
	// Under the install lock: an update being installed right now has recorded its probation
	// but not yet replaced the binary, and this start must not end that probation.
	unlock, err := lockInstall(g.StateDir)
	if err != nil {
		g.logf("update: cannot check for probation: %v", err)
		return false
	}
	_ = ChangeState(g.StateDir, func(s *State) {
		if s.Pending == nil {
			return
		}
		if s.Pending.Version != g.Current {
			// Another version runs. If the pending one is on disk, it was installed and not yet
			// started (this process began before it was put in place): it is still to be proven.
			// Otherwise (put back by hand, or replaced) its probation is over.
			probe := g.Probe
			if probe == nil {
				probe = RunVersion
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if onDisk, err := probe(ctx, g.Binary); err != nil || onDisk != s.Pending.Version {
				s.Pending = nil
			}
			return
		}
		s.Pending.Starts++
		cp := *s.Pending
		p = &cp
	})
	unlock()
	if p == nil {
		return false
	}
	max := g.MaxStarts
	if max <= 0 {
		max = DefaultMaxStarts
	}
	g.mu.Lock()
	g.watching = true
	g.mu.Unlock()
	if p.Starts > max {
		return g.Fail(fmt.Sprintf("%s started %d times without connecting", g.Current, p.Starts-1))
	}
	g.logf("update: %s is on probation (start %d of %d): it goes back to %s unless it connects", g.Current, p.Starts, max, p.From)
	return false
}

// Watching reports whether this run is on probation.
func (g *Guard) Watching() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.watching
}

// Healthy ends probation: the new version stays.
func (g *Guard) Healthy() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.watching {
		return
	}
	if err := ChangeState(g.StateDir, func(s *State) {
		if s.Pending != nil && s.Pending.Version == g.Current {
			s.Pending = nil
		}
	}); err != nil {
		// Still on probation on disk: the next connect tries again.
		g.logf("update: cannot record that %s is up: %v", g.Current, err)
		return
	}
	g.watching = false
	g.logf("update: %s is up and connected; the previous binary stays at %s (`outpost-host update --rollback`)", g.Current, PrevPath(g.Binary))
}

// Fail ends probation by putting the previous binary back. It returns true when it did: the
// caller should restart into it.
func (g *Guard) Fail(reason string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.watching {
		return false
	}
	g.watching = false
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	back, err := Rollback(ctx, g.StateDir, g.Binary, g.Current, reason, g.Probe)
	if err != nil {
		// Probation goes on: the next start tries again, and connecting still ends it.
		g.watching = true
		g.logf("update: %s failed its probation (%s), and cannot be rolled back: %v", g.Current, reason, err)
		_ = ChangeState(g.StateDir, func(s *State) {
			s.Result, s.Error = ResultFailed, fmt.Sprintf("%s failed its probation (%s); rollback failed: %v", g.Current, reason, err)
		})
		return false
	}
	g.logf("update: rolled back from %s to %s: %s", g.Current, back, reason)
	return true
}

// ErrNoPrevious means there is no previous binary to roll back to.
var ErrNoPrevious = errors.New("no previous binary")
