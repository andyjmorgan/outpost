package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/andyjmorgan/outpost/internal/host/filelock"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// maxBinary bounds a download: the agent is tens of megabytes.
const maxBinary = 300 << 20

// Updater checks one source and replaces one binary.
type Updater struct {
	// Current is the running version.
	Current string
	Source  Source
	// Binary is the absolute path of the file to replace.
	Binary string
	// GOOS and GOARCH default to this build's.
	GOOS, GOARCH string
	HTTP         *http.Client
	// Probe runs a verified download and returns the version it prints, so a binary that cannot
	// start here is never put in place. Nil runs "<path> version".
	Probe func(ctx context.Context, path string) (string, error)
	// StateDir, when set, gets update.json: what `outpost-host status` shows.
	StateDir string
	// Keys are the release keys signatures are checked against. Nil means the built-in ones.
	Keys []ReleaseKey
	// Retry offers a version even though it was rolled back on this machine (a person asked).
	Retry bool
	Logf  func(format string, args ...any)
}

func (u *Updater) logf(format string, args ...any) {
	if u.Logf != nil {
		u.Logf(format, args...)
	}
}

func (u *Updater) platform() (string, string) {
	goos, goarch := u.GOOS, u.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func (u *Updater) client() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return Client()
}

// Check asks the source for its newest release. newer is true only when it is a release
// strictly newer than the running one.
func (u *Updater) Check(ctx context.Context) (rel *Release, newer bool, err error) {
	goos, goarch := u.platform()
	rel, err = u.Source.Latest(ctx, goos, goarch)
	if err != nil {
		u.save(func(s *State) { s.Result, s.Error = ResultFailed, err.Error() })
		return nil, false, err
	}
	newer = Newer(u.Current, rel.Version)
	if newer && !u.Retry && u.StateDir != "" {
		// A version that was rolled back on this machine waits for a newer one (or a person).
		if st, _ := LoadState(u.StateDir); st != nil && st.RolledBack == rel.Version {
			u.save(func(s *State) { s.Latest, s.Error, s.Result = rel.Version, "", ResultHeld })
			return rel, false, nil
		}
	}
	if newer {
		if err = u.verify(ctx, rel); err != nil {
			err = fmt.Errorf("refusing %s: %w", rel.Version, err)
			u.save(func(s *State) { s.Latest, s.Result, s.Error = rel.Version, ResultFailed, err.Error() })
			return nil, false, err
		}
	}
	u.save(func(s *State) {
		s.Latest, s.Error, s.Result = rel.Version, "", ResultCurrent
		if newer {
			s.Result = ResultAvailable
		}
	})
	return rel, newer, nil
}

// fetch reads a small file from a release.
func (u *Updater) fetch(ctx context.Context, rawURL string, header http.Header, limit int64) ([]byte, error) {
	resp, err := get(ctx, u.client(), rawURL, header)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("larger than it can be")
	}
	return data, nil
}

// verify fetches the release's SHA256SUMS and its signature, checks the signature against the
// keys built into this binary and the version offered, and only then takes the binary's digest
// from SHA256SUMS.
func (u *Updater) verify(ctx context.Context, rel *Release) error {
	if rel.verified {
		return nil
	}
	if rel.SigURL == "" {
		return fmt.Errorf("%w: the release has no %s", ErrSignature, SigName)
	}
	sig, err := u.fetch(ctx, rel.SigURL, rel.requestHeader(ctx), 64<<10)
	if errors.Is(err, ErrNoRelease) {
		return fmt.Errorf("%w: %s is missing (%v)", ErrSignature, SigName, err)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", SigName, err)
	}
	sums, err := u.fetch(ctx, rel.SumsURL, rel.requestHeader(ctx), 1<<20)
	if err != nil {
		return fmt.Errorf("SHA256SUMS: %w", err)
	}
	keys := u.Keys
	if keys == nil {
		keys = releaseKeys
	}
	key, err := VerifySums(rel.Version, sums, sig, keys)
	if err != nil {
		return err
	}
	parsed, err := ParseSums(bytes.NewReader(sums))
	if err != nil {
		return err
	}
	sum, ok := parsed[rel.Asset]
	if !ok {
		return fmt.Errorf("the signed SHA256SUMS of %s does not list %s", rel.Version, rel.Asset)
	}
	rel.SHA256, rel.verified = sum, true
	u.logf("update: %s is signed by the %s release key (%s)", rel.Version, key.Name, Fingerprint(key.Key))
	return nil
}

// ErrChecksum means a download did not match the signed digest. It was deleted, not run.
var ErrChecksum = errors.New("checksum mismatch")

// ErrHeld means the release waits: it was rolled back here, or the running version has not yet
// finished its probation. `outpost-host update` installs it anyway.
var ErrHeld = errors.New("held back")

// ErrDowngrade means the release is not newer than what is running.
var ErrDowngrade = errors.New("not newer than the running version")

// Apply downloads the release beside the binary, verifies it, and renames it into place. The
// running binary is untouched until the new one is complete, verified and has started once.
func (u *Updater) Apply(ctx context.Context, rel *Release) (err error) {
	defer func() {
		if err != nil {
			result := ResultFailed
			if errors.Is(err, ErrHeld) {
				result = ResultHeld
			}
			u.save(func(s *State) { s.Result, s.Error = result, err.Error() })
		}
	}()
	if !Newer(u.Current, rel.Version) {
		return fmt.Errorf("%s is %w %s", rel.Version, ErrDowngrade, u.Current)
	}
	if err = u.verify(ctx, rel); err != nil {
		return fmt.Errorf("refusing %s: %w", rel.Version, err)
	}
	probe := u.Probe
	if probe == nil {
		probe = RunVersion
	}
	var st *State
	if u.StateDir != "" {
		unlock, lerr := lockInstall(u.StateDir)
		if lerr != nil {
			return lerr
		}
		defer unlock()
		// What may have changed since Check, under the lock: a rollback by hand, or probation.
		if st, _ = LoadState(u.StateDir); st != nil && !u.Retry && st.RolledBack == rel.Version {
			return fmt.Errorf("%s was rolled back on this machine: %w", rel.Version, ErrHeld)
		}
	}
	onDisk, perr := probe(ctx, u.Binary)
	if perr == nil && onDisk == rel.Version {
		// Already in place (`outpost-host update --no-restart` while this agent ran): the
		// previous binary kept then must stay what it is, so there is nothing to do but restart.
		u.logf("update: %s is already installed at %s", rel.Version, u.Binary)
		return nil
	}
	if p := pendingOf(st); p != nil && !u.Retry {
		switch {
		case p.Version == u.Current:
			// Replacing it now would make the unproven version the one to go back to.
			return fmt.Errorf("%s is still on probation: %w", u.Current, ErrHeld)
		case perr == nil && onDisk == p.Version:
			// Installed, and not run yet: run it, and prove it, first.
			u.logf("update: %s is installed and has not run yet: restarting into it before anything newer", p.Version)
			return nil
		}
	}
	dir := filepath.Dir(u.Binary)
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(u.Binary); err == nil {
		mode = fi.Mode().Perm() | 0o100
	}
	// What an interrupted update left behind.
	for _, pattern := range []string{".outpost-host.new-*", ".outpost-host.prev-*", ".outpost-host.old-*"} {
		old, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, p := range old {
			_ = os.Remove(p)
		}
	}
	tmp, err := os.CreateTemp(dir, ".outpost-host.new-*"+exeSuffix)
	if err != nil {
		return fmt.Errorf("cannot write beside %s: %w", u.Binary, err)
	}
	defer func() {
		tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	resp, err := get(ctx, u.client(), rel.URL, rel.requestHeader(ctx))
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(resp.Body, maxBinary+1))
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if n > maxBinary {
		return errors.New("download: larger than an agent can be")
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, rel.SHA256) {
		return fmt.Errorf("%w: %s is %s, the release says %s", ErrChecksum, rel.Asset, got, rel.SHA256)
	}
	// Only now does the file become executable.
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	got, err := probe(ctx, tmp.Name())
	if err != nil {
		return fmt.Errorf("the new binary does not run here: %w", err)
	}
	if got != rel.Version {
		return fmt.Errorf("the new binary says it is %q, the release says %s", got, rel.Version)
	}
	// The new version is on probation until it has started and connected (see Guard). The
	// record is what makes a rollback possible, so it is written before the binary changes.
	now := time.Now().UTC()
	unrecord := func() {}
	if u.StateDir != "" {
		var before *Pending
		if err = u.saveChecked(func(s *State) {
			before = s.Pending
			s.Pending = &Pending{Version: rel.Version, From: u.Current, At: now}
		}); err != nil {
			return fmt.Errorf("recording the update for a rollback: %w", err)
		}
		unrecord = func() { _ = ChangeState(u.StateDir, func(s *State) { s.Pending = before }) }
	}
	// The running binary stays beside the new one, for a rollback that needs no network. The
	// one kept before comes back if the update goes no further.
	finish, err := keepPrevious(u.Binary)
	if err != nil {
		unrecord()
		return fmt.Errorf("keeping the running binary for a rollback: %w", err)
	}
	if err = replaceBinary(tmp.Name(), u.Binary); err != nil {
		finish(true)
		unrecord()
		return err
	}
	finish(false)
	syncDir(dir)
	u.save(func(s *State) {
		s.Result, s.Error, s.UpdatedAt, s.UpdatedFrom, s.Latest = ResultUpdated, "", now, u.Current, rel.Version
		s.RolledBack, s.RolledBackTo, s.RolledBackAt, s.RollbackReason = "", "", time.Time{}, ""
	})
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// PrevPath is where the binary an update replaced is kept: outpost-host.prev, or
// outpost-host.prev.exe on Windows, which runs a program by its extension.
func PrevPath(binary string) string {
	if exeSuffix != "" && strings.HasSuffix(strings.ToLower(binary), exeSuffix) {
		return binary[:len(binary)-len(exeSuffix)] + ".prev" + exeSuffix
	}
	return binary + ".prev"
}

func pendingOf(s *State) *Pending {
	if s == nil {
		return nil
	}
	return s.Pending
}

// tempName is a fresh, unused name in dir.
func tempName(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	f.Close()
	return name, os.Remove(name)
}

// keepPrevious makes PrevPath(binary) the binary as it is now: a hard link where the file
// system allows (the update renames over the name, so the old file lives on), else a copy.
// finish(true) puts back the previous binary kept before; finish(false) lets it go.
func keepPrevious(binary string) (finish func(restore bool), err error) {
	dir, prev := filepath.Dir(binary), PrevPath(binary)
	saved := ""
	if _, err := os.Stat(prev); err == nil {
		if saved, err = tempName(dir, ".outpost-host.prev-*"+exeSuffix); err != nil {
			return nil, err
		}
		if err := os.Link(prev, saved); err != nil {
			saved = "" // no way to keep it: it is replaced either way
		}
	}
	finish = func(restore bool) {
		if saved == "" {
			return
		}
		if restore {
			_ = os.Rename(saved, prev)
		} else {
			_ = os.Remove(saved)
		}
	}
	name, err := tempName(dir, ".outpost-host.prev-*"+exeSuffix)
	if err != nil {
		finish(false)
		return nil, err
	}
	if err := os.Link(binary, name); err != nil {
		if err := copyFile(binary, name); err != nil {
			_ = os.Remove(name)
			finish(false)
			return nil, err
		}
	}
	if err := os.Rename(name, prev); err != nil {
		_ = os.Remove(name)
		finish(false)
		return nil, err
	}
	return finish, nil
}

// copyFile copies src to a new file dst with src's mode, and syncs it.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// RunVersion runs "<path> version" and returns the version in "outpost-host <version> (…)".
func RunVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) < 2 || f[0] != "outpost-host" {
		return "", errors.New("unexpected output from `version`")
	}
	return f[1], nil
}

// Results in update.json.
const (
	ResultCurrent   = "up to date"
	ResultAvailable = "update available"
	ResultUpdated   = "updated"
	ResultFailed    = "failed"
	ResultOff       = "off"
	// ResultRolledBack: a new version was taken out again and the previous binary put back.
	ResultRolledBack = "rolled back"
	// ResultHeld: the newest release is one that was rolled back here; it is not retried.
	ResultHeld = "held back"
)

// Pending is an installed version that has not yet shown it works: it has to start and connect
// before the previous binary is given up on.
type Pending struct {
	Version string    `json:"version"`
	From    string    `json:"from"`
	At      time.Time `json:"at"`
	// Starts counts how often the new version has started without connecting.
	Starts int `json:"starts"`
}

// State is the last thing the updater did, for `outpost-host status`.
type State struct {
	Source      string    `json:"source,omitempty"`
	Current     string    `json:"current"`
	Latest      string    `json:"latest,omitempty"`
	CheckedAt   time.Time `json:"checkedAt,omitzero"`
	Result      string    `json:"result"`
	Error       string    `json:"error,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt,omitzero"`
	UpdatedFrom string    `json:"updatedFrom,omitempty"`
	// Reason says why updates are off.
	Reason string `json:"reason,omitempty"`
	// Pending is the version on probation after an update, if any.
	Pending *Pending `json:"pending,omitempty"`
	// RolledBack is the version last taken out again, RolledBackTo the one put back, and
	// RollbackReason why.
	RolledBack     string    `json:"rolledBack,omitempty"`
	RolledBackTo   string    `json:"rolledBackTo,omitempty"`
	RolledBackAt   time.Time `json:"rolledBackAt,omitzero"`
	RollbackReason string    `json:"rollbackReason,omitempty"`
	// Waiting says what a release that is ready to go in is waiting for ("2 sessions need
	// you"), and WaitingFor which release. Both are empty when nothing is held up.
	Waiting    string `json:"waiting,omitempty"`
	WaitingFor string `json:"waitingFor,omitempty"`
}

// stateMu serialises this process's changes to update.json: the updater and the guard both
// write it. update.lock does the same between processes (the service and `outpost-host update`).
var stateMu sync.Mutex

// ChangeState applies change to update.json (an empty State when there is none yet).
func ChangeState(dir string, change func(*State)) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	unlock, err := lockFile(dir, "update.lock")
	if err != nil {
		return err
	}
	defer unlock()
	s, err := LoadState(dir)
	if err != nil {
		s = &State{}
	}
	change(s)
	return SaveState(dir, *s)
}

func statePath(dir string) string { return filepath.Join(dir, "update.json") }

// LoadState reads update.json.
func LoadState(dir string) (*State, error) {
	data, err := os.ReadFile(statePath(dir))
	if err != nil {
		return nil, err
	}
	var s State
	return &s, json.Unmarshal(data, &s)
}

// SaveState writes update.json.
func SaveState(dir string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Durable before it is in place: the probation record decides whether a rollback can happen
	// after a power cut.
	tmp := statePath(dir) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, statePath(dir)); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// lockFile takes an exclusive lock on dir/name, shared with other processes. A process holds
// at most one lock on a file at a time (stateMu and installMu make sure of that).
func lockFile(dir, name string) (unlock func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = filelock.Unlock(f)
		f.Close()
	}, nil
}

// installMu and install.lock serialise replacing the binary: the service and
// `outpost-host update` must not both keep a "previous" binary and install over it.
var installMu sync.Mutex

func lockInstall(stateDir string) (unlock func(), err error) {
	installMu.Lock()
	release, err := lockFile(stateDir, "install.lock")
	if err != nil {
		installMu.Unlock()
		return nil, err
	}
	return func() { release(); installMu.Unlock() }, nil
}

func (u *Updater) save(change func(*State)) { _ = u.saveChecked(change) }

func (u *Updater) saveChecked(change func(*State)) error {
	if u.StateDir == "" {
		return nil
	}
	return ChangeState(u.StateDir, func(s *State) {
		s.Current, s.CheckedAt, s.Reason = u.Current, time.Now().UTC(), ""
		if u.Source != nil {
			s.Source = u.Source.Name()
		}
		change(s)
	})
}

// Hold is what restarting the agent now would cut short.
type Hold struct {
	// Turns counts sessions in the middle of a turn.
	Turns int
	// NeedYou counts sessions waiting on the person: an approval, a question, a plan to
	// review or a form to fill in.
	NeedYou int
	// Background counts tasks sessions left running beside the conversation: background
	// shells and sub-agents. A restart stops them.
	Background int
}

// Quiet says nothing would be cut short.
func (h Hold) Quiet() bool { return h.Turns == 0 && h.NeedYou == 0 && h.Background == 0 }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// String says what is held up, for a person: "2 sessions need you", "1 turn running".
func (h Hold) String() string {
	var parts []string
	if h.NeedYou > 0 {
		parts = append(parts, plural(h.NeedYou, "session needs you", "sessions need you"))
	}
	if h.Turns > 0 {
		parts = append(parts, plural(h.Turns, "turn running", "turns running"))
	}
	if h.Background > 0 {
		parts = append(parts, plural(h.Background, "background task running", "background tasks running"))
	}
	return strings.Join(parts, " and ")
}

// Loop is how the running agent keeps itself current.
type Loop struct {
	// First is the wait before the first check; Every the time between checks. Both are jittered.
	First, Every time.Duration
	// Busy says what a restart would cut short. An update waits while a session needs the
	// person, however long that takes: the decision is theirs to make, and a restart takes it
	// away from the agent that asked. It waits for running turns and background tasks (shells,
	// sub-agents) too, but only up to MaxWait, so one that never ends cannot hold updates off.
	Busy    func() Hold
	MaxWait time.Duration
	// Poll is how often Busy is asked while waiting.
	Poll time.Duration
}

// Defaults.
const (
	DefaultFirst   = 45 * time.Second
	DefaultEvery   = 4 * time.Hour
	DefaultMaxWait = 12 * time.Hour
)

func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	// ±20%.
	return d - d/5 + time.Duration(rand.Int64N(int64(2*d/5)+1))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Run checks on a schedule until it has replaced the binary, and returns that release: the
// caller restarts into it. It returns nil when ctx ends first. Failures are logged and retried
// at the next check.
func (u *Updater) Run(ctx context.Context, l Loop) *Release {
	if l.Every <= 0 {
		l.Every = DefaultEvery
	}
	if l.MaxWait <= 0 {
		l.MaxWait = DefaultMaxWait
	}
	if l.Poll <= 0 {
		l.Poll = 30 * time.Second
	}
	wait := jitter(l.First)
	for {
		if !sleep(ctx, wait) {
			return nil
		}
		wait = jitter(l.Every)
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		rel, newer, err := u.Check(cctx)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				u.logf("update: checking the %s source: %v", u.Source.Name(), err)
			}
			continue
		}
		if !newer {
			continue
		}
		u.logf("update: %s is available (running %s)", rel.Version, u.Current)
		deadline := time.Now().Add(l.MaxWait)
		rel, stop := u.holdFor(ctx, l, rel, deadline)
		if stop {
			return nil
		}
		if rel == nil {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		err = u.Apply(actx, rel)
		if errors.Is(err, ErrChecksum) && ctx.Err() == nil {
			// The download serves whatever is offered now. If the offer moved on between the
			// check and the download, the bytes are another release's: read the offer once more
			// and install that, rather than wait hours for the next check.
			if fresh, _ := u.reread(actx, rel); fresh != nil && (fresh.Version != rel.Version || fresh.SHA256 != rel.SHA256) {
				u.logf("update: the offer changed during the download of %s: installing %s instead", rel.Version, fresh.Version)
				rel = fresh
				err = u.Apply(actx, rel)
			}
		}
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				u.logf("update: %s not installed: %v", rel.Version, err)
			}
			continue
		}
		u.logf("update: installed %s over %s", rel.Version, u.Current)
		// Something may have started while the release downloaded. The new binary is in place
		// either way; this process restarts into it once nothing is held up.
		if u.waitQuiet(ctx, l, rel.Version, deadline, time.Time{}) != waitDone {
			return nil
		}
		return rel
	}
}

// holdFor waits for a moment to install rel, then reads the offer again and returns what is
// offered now: the pin or the target can move on, or be withdrawn, during a wait of hours, and
// the download always serves the current offer. While it waits it also reads the offer every
// l.Every, so update.json names the release actually waiting and a withdrawn one stops the
// wait. It returns nil when nothing newer is offered any more or the offer cannot be read before
// installing, and stop when ctx ends.
func (u *Updater) holdFor(ctx context.Context, l Loop, rel *Release, deadline time.Time) (_ *Release, stop bool) {
	for {
		w := u.waitQuiet(ctx, l, rel.Version, deadline, time.Now().Add(jitter(l.Every)))
		if w == waitCancelled {
			return nil, true
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		fresh, gone := u.reread(cctx, rel)
		cancel()
		if ctx.Err() != nil {
			return nil, true
		}
		switch {
		case w == waitRecheck && fresh == nil && !gone:
			// The source could not be reached: keep waiting with what was offered; it is read
			// again before anything is installed.
			continue
		case w == waitRecheck && fresh != nil:
			rel = fresh
			continue
		}
		if w == waitRecheck {
			// Withdrawn while waiting: nothing is held up any more.
			u.setWaiting("", "")
		}
		return fresh, false
	}
}

// reread checks the offer again after rel was offered. It returns the release to install now:
// rel itself, or what replaced it. It returns nil when the check failed, or when nothing newer
// is offered any more (gone).
func (u *Updater) reread(ctx context.Context, rel *Release) (fresh *Release, gone bool) {
	fresh, newer, err := u.Check(ctx)
	switch {
	case err != nil:
		if ctx.Err() == nil {
			u.logf("update: checking the %s source again for %s: %v", u.Source.Name(), rel.Version, err)
		}
		return nil, false
	case !newer:
		u.logf("update: %s is no longer offered (the %s source offers %s): not installing it", rel.Version, u.Source.Name(), fresh.Version)
		return nil, true
	case fresh.Version != rel.Version:
		u.logf("update: the offer changed while waiting: %s is now %s", rel.Version, fresh.Version)
	}
	return fresh, false
}

// setWaiting records what an update waits for, leaving the rest of update.json as it was.
func (u *Updater) setWaiting(what, version string) {
	if u.StateDir != "" {
		_ = ChangeState(u.StateDir, func(s *State) { s.Waiting, s.WaitingFor = what, version })
	}
}

type waitResult int

const (
	waitDone      waitResult = iota // nothing would be cut short, or the cap was reached
	waitRecheck                     // still waiting, and the offer is due to be read again
	waitCancelled                   // ctx ended
)

// waitQuiet waits until nothing would be cut short by a restart, recording what it waits for
// in update.json for `outpost-host status`. Sessions that need the person hold it back for as
// long as they do; running turns and background tasks only until deadline. When recheck is
// set and passes first, it returns waitRecheck and leaves the wait recorded.
func (u *Updater) waitQuiet(ctx context.Context, l Loop, version string, deadline, recheck time.Time) waitResult {
	if l.Busy == nil {
		return waitDone
	}
	shown, result := "", waitDone
	defer func() {
		if shown != "" && result != waitRecheck {
			u.setWaiting("", "")
		}
	}()
	for {
		h := l.Busy()
		if h.NeedYou == 0 && !h.Quiet() && !time.Now().Before(deadline) {
			u.logf("update: installing %s although %s: waited %s", version, h, l.MaxWait)
			return waitDone
		}
		if h.Quiet() {
			return waitDone
		}
		if s := h.String(); s != shown {
			u.logf("update: %s waits: %s", version, s)
			shown = s
			u.setWaiting(s, version)
		}
		if !recheck.IsZero() && !time.Now().Before(recheck) {
			result = waitRecheck
			return result
		}
		if !sleep(ctx, l.Poll) {
			result = waitCancelled
			return result
		}
	}
}
