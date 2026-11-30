package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	Logf     func(format string, args ...any)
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
	u.save(func(s *State) {
		s.Latest, s.Error, s.Result = rel.Version, "", ResultCurrent
		if newer {
			s.Result = ResultAvailable
		}
	})
	return rel, newer, nil
}

// ErrChecksum means a download did not match the published digest. It was deleted, not run.
var ErrChecksum = errors.New("checksum mismatch")

// ErrDowngrade means the release is not newer than what is running.
var ErrDowngrade = errors.New("not newer than the running version")

// Apply downloads the release beside the binary, verifies it, and renames it into place. The
// running binary is untouched until the new one is complete, verified and has started once.
func (u *Updater) Apply(ctx context.Context, rel *Release) (err error) {
	defer func() {
		if err != nil {
			u.save(func(s *State) { s.Result, s.Error = ResultFailed, err.Error() })
		}
	}()
	if !Newer(u.Current, rel.Version) {
		return fmt.Errorf("%s is %w %s", rel.Version, ErrDowngrade, u.Current)
	}
	if !validDigest(rel.SHA256) {
		return errors.New("the release has no SHA-256")
	}
	dir := filepath.Dir(u.Binary)
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(u.Binary); err == nil {
		mode = fi.Mode().Perm() | 0o100
	}
	// What an interrupted update left behind.
	if old, _ := filepath.Glob(filepath.Join(dir, ".outpost-host.new-*")); len(old) > 0 {
		for _, p := range old {
			_ = os.Remove(p)
		}
	}
	tmp, err := os.CreateTemp(dir, ".outpost-host.new-*")
	if err != nil {
		return fmt.Errorf("cannot write beside %s: %w", u.Binary, err)
	}
	defer func() {
		tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	resp, err := get(ctx, u.client(), rel.URL, rel.header)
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
	probe := u.Probe
	if probe == nil {
		probe = RunVersion
	}
	got, err := probe(ctx, tmp.Name())
	if err != nil {
		return fmt.Errorf("the new binary does not run here: %w", err)
	}
	if got != rel.Version {
		return fmt.Errorf("the new binary says it is %q, the release says %s", got, rel.Version)
	}
	if err = os.Rename(tmp.Name(), u.Binary); err != nil {
		return err
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		d.Close()
	}
	u.save(func(s *State) {
		s.Result, s.Error, s.UpdatedAt, s.UpdatedFrom, s.Latest = ResultUpdated, "", time.Now().UTC(), u.Current, rel.Version
	})
	return nil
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
)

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
	tmp := statePath(dir) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statePath(dir))
}

func (u *Updater) save(change func(*State)) {
	if u.StateDir == "" {
		return
	}
	s, err := LoadState(u.StateDir)
	if err != nil {
		s = &State{}
	}
	s.Current, s.CheckedAt, s.Reason = u.Current, time.Now().UTC(), ""
	if u.Source != nil {
		s.Source = u.Source.Name()
	}
	change(s)
	_ = SaveState(u.StateDir, *s)
}

// Loop is how the running agent keeps itself current.
type Loop struct {
	// First is the wait before the first check; Every the time between checks. Both are jittered.
	First, Every time.Duration
	// Busy reports whether a turn is running. An update waits for a quiet moment, up to MaxWait.
	Busy    func() bool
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
		// Wait for a moment when no turn is running. Sessions survive a restart, so after
		// MaxWait the update goes ahead anyway.
		deadline := time.Now().Add(l.MaxWait)
		for waited := false; l.Busy != nil && l.Busy() && time.Now().Before(deadline); waited = true {
			if !waited {
				u.logf("update: waiting for running turns to finish")
			}
			if !sleep(ctx, l.Poll) {
				return nil
			}
		}
		actx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		err = u.Apply(actx, rel)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				u.logf("update: %s not installed: %v", rel.Version, err)
			}
			continue
		}
		u.logf("update: installed %s over %s", rel.Version, u.Current)
		return rel
	}
}
