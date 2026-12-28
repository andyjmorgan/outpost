//go:build unix

package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// autoFixture is a machine with only Claude Code installed, at 1.0.0, whose registry says
// 1.1.0 is out. Its updater moves it to 1.1.0, or fails while fail exists.
type autoFixture struct {
	dir, fail string
	s         *Service
	now       time.Time
	on, busy  bool
	busyAsked int
	logs      []string
	mu        sync.Mutex
}

func newAutoFixture(t *testing.T) *autoFixture {
	t.Helper()
	f := &autoFixture{dir: t.TempDir(), now: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), on: true}
	ver := filepath.Join(f.dir, "version")
	f.fail = filepath.Join(f.dir, "fail")
	_ = os.WriteFile(ver, []byte("1.0.0"), 0o644)
	fakeCLI(t, f.dir, "claude", `if [ "$1" = "--version" ]; then echo "$(cat `+ver+`) (Claude Code)"; exit 0; fi
if [ "$1" = "update" ]; then if [ -f `+f.fail+` ]; then echo "registry unreachable"; exit 1; fi; echo 1.1.0 > `+ver+`; exit 0; fi
exit 2`)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/@anthropic-ai/claude-code/latest" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"version":"1.1.0"}`)
	}))
	t.Cleanup(registry.Close)
	f.s = &Service{
		Env:       func() []string { return []string{"PATH=" + f.dir + ":/usr/bin:/bin"} },
		Registry:  registry.URL,
		StatePath: filepath.Join(f.dir, "state", "tools.json"),
		Allowed:   func() bool { return f.on },
		Busy: func(_ context.Context, harness string) (bool, error) {
			f.busyAsked++
			return f.busy, nil
		},
		Now: func() time.Time { return f.now },
		Logf: func(format string, args ...any) {
			f.mu.Lock()
			f.logs = append(f.logs, fmt.Sprintf(format, args...))
			f.mu.Unlock()
		},
	}
	return f
}

func (f *autoFixture) version(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "version"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func (f *autoFixture) logged(part string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.logs {
		if strings.Contains(l, part) {
			return true
		}
	}
	return false
}

// Off by default, and off when either the machine's setting or the account's switch is.
func TestAutoUpdateNeedsTheSettingAndTheSwitch(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	if f.s.AutoUpdate().Enabled {
		t.Fatal("Update CLIs when idle must start off")
	}
	f.now = f.now.Add(48 * time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 0 || f.version(t) != "1.0.0" {
		t.Fatalf("updated with the setting off: %v", tried)
	}
	if _, err := f.s.SetAutoUpdate(true); err != nil {
		t.Fatal(err)
	}
	f.on = false
	if tried := f.s.AutoPass(ctx); len(tried) != 0 || f.version(t) != "1.0.0" {
		t.Fatalf("updated with the account's switch off: %v", tried)
	}
	f.s.Allowed = nil
	if tried := f.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("updated with no switch at all: %v", tried)
	}
}

// A version is installed only once it has been the newest for a day.
func TestAutoUpdateWaitsADay(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	if _, err := f.s.SetAutoUpdate(true); err != nil {
		t.Fatal(err)
	}
	if tried := f.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("updated to a version first seen just now: %v", tried)
	}
	f.now = f.now.Add(23 * time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("updated to a version seen 23 hours ago: %v", tried)
	}
	// What was seen survives a restart of the agent: the wait does not start again.
	f.s.auto = nil
	f.now = f.now.Add(time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 1 || tried[0] != "claude" || f.version(t) != "1.1.0" {
		t.Fatalf("not updated after a day: %v, on %s", tried, f.version(t))
	}
	if !f.logged("auto-update claude 1.0.0 to 1.1.0: done") {
		t.Fatalf("an automatic update must be logged: %q", f.logs)
	}
	status := wire.Each(f.s.Check(ctx), f.s.statusWire)
	if len(status) != 1 || status[0].LastAuto == nil || !status[0].LastAuto.Ok || status[0].Available || status[0].LatestSince != nil {
		t.Fatalf("tools.check after the update: %+v", status)
	}
	if tried := f.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("an up-to-date CLI was updated again: %v", tried)
	}
}

// A session of the CLI working holds the update back, and that is asked just before updating.
func TestAutoUpdateWaitsForIdle(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	if _, err := f.s.SetAutoUpdate(true); err != nil {
		t.Fatal(err)
	}
	f.s.AutoPass(ctx) // first seen
	if f.busyAsked != 0 {
		t.Fatal("idle was asked before anything was due")
	}
	f.now = f.now.Add(25 * time.Hour)
	f.busy = true
	if tried := f.s.AutoPass(ctx); len(tried) != 0 || f.version(t) != "1.0.0" {
		t.Fatalf("updated during a turn: %v", tried)
	}
	if f.busyAsked != 1 || !f.logged("held back") {
		t.Fatalf("asked %d times, logged %q", f.busyAsked, f.logs)
	}
	f.s.AutoPass(ctx)
	f.mu.Lock()
	holds := 0
	for _, l := range f.logs {
		if strings.Contains(l, "held back") {
			holds++
		}
	}
	f.mu.Unlock()
	if holds != 1 {
		t.Fatalf("a hold is logged once, not every pass: %q", f.logs)
	}
	// Idle at the next pass: it updates.
	f.busy = false
	if tried := f.s.AutoPass(ctx); len(tried) != 1 || f.version(t) != "1.1.0" {
		t.Fatalf("not updated once idle: %v", tried)
	}
	// An error asking is taken as busy.
	g := newAutoFixture(t)
	g.s.Busy = func(context.Context, string) (bool, error) { return false, errors.New("store closed") }
	_, _ = g.s.SetAutoUpdate(true)
	g.s.AutoPass(ctx)
	g.now = g.now.Add(25 * time.Hour)
	if tried := g.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("updated when idle could not be told: %v", tried)
	}
}

// A failed update leaves the old version, shows in tools.check and is tried again only later.
func TestAutoUpdateFailureBacksOff(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	_, _ = f.s.SetAutoUpdate(true)
	f.s.AutoPass(ctx)
	f.now = f.now.Add(25 * time.Hour)
	_ = os.WriteFile(f.fail, nil, 0o644)
	if tried := f.s.AutoPass(ctx); len(tried) != 1 || f.version(t) != "1.0.0" {
		t.Fatalf("the failing update: %v, on %s", tried, f.version(t))
	}
	status := wire.Each(f.s.Check(ctx), f.s.statusWire)
	last := status[0].LastAuto
	if last == nil || last.Ok || last.Error == nil || !strings.Contains(*last.Error, "registry unreachable") || last.RetryAt == nil ||
		*last.RetryAt != wire.Time(f.now.Add(6*time.Hour)) || !status[0].Available || status[0].LatestSince == nil {
		t.Fatalf("tools.check after a failure: %+v %+v", status[0], last)
	}
	if !f.logged("failed (1 in a row") {
		t.Fatalf("a failure must be logged: %q", f.logs)
	}
	f.now = f.now.Add(5 * time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 0 {
		t.Fatalf("tried again within six hours: %v", tried)
	}
	f.now = f.now.Add(time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 1 {
		t.Fatalf("not tried again after six hours: %v", tried)
	}
	if got := f.s.lastAuto("claude").RetryAt; !got.Equal(f.now.Add(12 * time.Hour)) {
		t.Fatalf("the second failure waits 12 hours, not until %s", got)
	}
	os.Remove(f.fail)
	f.now = f.now.Add(12 * time.Hour)
	if tried := f.s.AutoPass(ctx); len(tried) != 1 || f.version(t) != "1.1.0" {
		t.Fatalf("not updated once the updater works: %v", tried)
	}
	if f.s.loadAuto().Tools["claude"].Failures != 0 {
		t.Fatal("a success clears the failures")
	}
}

// The setting is kept on the machine, in its state directory, readable only by its user.
func TestAutoUpdateSettingIsKept(t *testing.T) {
	f := newAutoFixture(t)
	st, err := f.s.SetAutoUpdate(true)
	if err != nil || !st.Enabled || st.ChangedAt == nil {
		t.Fatalf("set: %+v %v", st, err)
	}
	info, err := os.Stat(f.s.StatePath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("tools.json: %v %v", info, err)
	}
	again := &Service{StatePath: f.s.StatePath}
	if !again.AutoUpdate().Enabled {
		t.Fatal("the setting did not survive a restart")
	}
	if st, _ := again.SetAutoUpdate(false); st.Enabled {
		t.Fatal("could not turn it off")
	}
}
