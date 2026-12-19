package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseAndCompare(t *testing.T) {
	for _, bad := range []string{"", "dev", "3a4c332", "v1.2", "1.2.3.4", "v1.x.3", "v1.2.3-", "v-1.2.3", "v1..3"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	order := []string{"v0.1.9", "v0.1.10", "v0.2.0-rc1", "v0.2.0", "0.2.1", "v1.0.0"}
	for i, a := range order {
		for j, b := range order {
			va, _ := Parse(a)
			vb, _ := Parse(b)
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(va, vb); got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", a, b, got, want)
			}
		}
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"v0.1.5", "v0.1.6", true},
		{"v0.1.5", "v0.1.5", false},
		{"v0.1.6", "v0.1.5", false}, // never a downgrade
		{"dev", "v9.9.9", false},    // a development build stays put
		{"3a4c332", "v9.9.9", false},
		{"v0.1.5", "3a4c332", false}, // a server stamped with a commit offers nothing
		{"v0.1.5", "", false},
	}
	for _, c := range cases {
		if got := Newer(c.current, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestDisabled(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if r := Disabled("v0.1.1", false, env(nil)); r != "" {
		t.Errorf("a release build is on by default, got %q", r)
	}
	if Disabled("dev", false, env(nil)) == "" {
		t.Error("a dev build must be off")
	}
	if Disabled("v0.1.1", true, env(nil)) == "" {
		t.Error("--no-update must turn it off")
	}
	for _, v := range []string{"off", "OFF", "false", "0", "no"} {
		if Disabled("v0.1.1", false, env(map[string]string{EnvUpdate: v})) == "" {
			t.Errorf("%s=%s must turn it off", EnvUpdate, v)
		}
	}
}

func TestOnlyHTTPS(t *testing.T) {
	for _, ok := range []string{"https://example.com/x", "http://127.0.0.1:8080/x", "http://localhost/x", "http://[::1]:9/x"} {
		if err := checkURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://example.com/x", "ftp://example.com/x", "file:///etc/passwd", "http://127.0.0.1.example.com/x"} {
		if err := checkURL(bad); err == nil {
			t.Errorf("%s allowed", bad)
		}
	}
	if _, err := FromEnv(func(string) string { return "" }, "http://example.com", "", "t"); err == nil {
		t.Error("a plain-http server must be refused as a source")
	}
}

func digest(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// fixture is a server shipping one signed binary, and an installed agent to update.
type fixture struct {
	t        *testing.T
	body     []byte // what /download serves
	sum      string // what the manifest claims
	version  string
	sums     []byte // what /download/SHA256SUMS serves
	sig      []byte // what /download/SHA256SUMS.sig serves; nil answers 404
	key      ed25519.PrivateKey
	trusted  []ReleaseKey
	binary   string
	srv      *httptest.Server
	download atomic.Int32
	// mu guards what the server offers, for tests that move the offer while the loop runs.
	mu sync.Mutex
	// onDownload, when set, runs before a download is served.
	onDownload func()
}

// publish makes the server offer another signed release, as a pin or target change does.
func (f *fixture) publish(version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version, f.body = version, []byte("new agent "+version)
	f.sum = digest(f.body)
	f.signRelease()
}

// serve writes one of the fixture's fields under its lock.
func (f *fixture) serve(w http.ResponseWriter, field func() []byte) {
	f.mu.Lock()
	b := field()
	f.mu.Unlock()
	w.Write(b)
}

func testKey(t *testing.T) ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func newFixture(t *testing.T, version string) *fixture {
	f := &fixture{t: t, body: []byte("new agent " + version), version: version, key: testKey(t)}
	f.trusted = []ReleaseKey{{"current", pub(f.key)}}
	f.sum = digest(f.body)
	f.signRelease()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /download/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		f.serve(w, func() []byte { return f.sums })
	})
	mux.HandleFunc("GET /download/SHA256SUMS.sig", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		missing := f.sig == nil
		f.mu.Unlock()
		if missing {
			http.NotFound(w, r)
			return
		}
		f.serve(w, func() []byte { return f.sig })
	})
	mux.HandleFunc("GET /api/v1/agent/latest", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		m := Manifest{Version: f.version, Assets: []ManifestAsset{{Name: "outpost-host-linux-amd64", OS: "linux", Arch: "amd64", SHA256: f.sum}}}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /download/outpost-host-linux-amd64", func(w http.ResponseWriter, r *http.Request) {
		if f.download.Add(1) == 1 && f.onDownload != nil {
			f.onDownload()
		}
		f.serve(w, func() []byte { return f.body })
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.binary = filepath.Join(t.TempDir(), "outpost-host")
	if err := os.WriteFile(f.binary, []byte("old agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// signRelease publishes SHA256SUMS for the real body (and another file), signed with f.key.
func (f *fixture) signRelease() {
	f.sums = []byte(digest(f.body) + "  outpost-host-linux-amd64\n" + digest([]byte("server")) + "  outpost-linux-amd64\n")
	f.sig = Sign(f.key, f.version, f.sums)
}

func (f *fixture) updater(current string) *Updater {
	return &Updater{Current: current, Binary: f.binary, GOOS: "linux", GOARCH: "amd64", StateDir: f.t.TempDir(), Keys: f.trusted,
		Source: &ServerSource{ControlPlane: f.srv.URL, HTTP: Client(), UserAgent: "test"},
		// The stand-in binary is not a program: say what a real one would print.
		Probe: func(_ context.Context, path string) (string, error) {
			b, err := os.ReadFile(path)
			return strings.TrimPrefix(string(b), "new agent "), err
		}}
}

func (f *fixture) installed() string {
	b, err := os.ReadFile(f.binary)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// leftovers are files beside the binary that are not the binary or the previous one.
func (f *fixture) leftovers() []string {
	entries, _ := os.ReadDir(filepath.Dir(f.binary))
	var out []string
	for _, e := range entries {
		if e.Name() != filepath.Base(f.binary) && e.Name() != filepath.Base(PrevPath(f.binary)) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestApplyReplacesTheBinary(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	// A leftover from an update that was interrupted.
	stale := filepath.Join(filepath.Dir(f.binary), ".outpost-host.new-123")
	os.WriteFile(stale, []byte("half"), 0o600)
	u := f.updater("v0.1.7")
	ctx := context.Background()
	rel, newer, err := u.Check(ctx)
	if err != nil || !newer || rel.Version != "v0.1.8" {
		t.Fatalf("Check = %+v, %v, %v", rel, newer, err)
	}
	if st, _ := LoadState(u.StateDir); st == nil || st.Result != ResultAvailable || st.Latest != "v0.1.8" {
		t.Fatalf("state after check: %+v", st)
	}
	if err := u.Apply(ctx, rel); err != nil {
		t.Fatal(err)
	}
	if got := f.installed(); got != "new agent v0.1.8" {
		t.Fatalf("binary is %q", got)
	}
	fi, _ := os.Stat(f.binary)
	// Windows has no execute bits to check.
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, want 0755", fi.Mode().Perm())
	}
	if l := f.leftovers(); len(l) != 0 {
		t.Errorf("left beside the binary: %v", l)
	}
	st, _ := LoadState(u.StateDir)
	if st == nil || st.Result != ResultUpdated || st.UpdatedFrom != "v0.1.7" || st.Source != "server" {
		t.Fatalf("state after apply: %+v", st)
	}
	if st.Pending == nil || st.Pending.Version != "v0.1.8" || st.Pending.From != "v0.1.7" {
		t.Fatalf("the new version is not on probation: %+v", st.Pending)
	}
	if prev, _ := os.ReadFile(PrevPath(f.binary)); string(prev) != "old agent" {
		t.Fatalf("the previous binary is %q", prev)
	}
}

func TestChecksumFailureLeavesTheBinaryAlone(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	f.body = []byte("tampered with") // the manifest still carries the digest of the real one
	u := f.updater("v0.1.7")
	probed := false
	u.Probe = func(_ context.Context, path string) (string, error) {
		if path == f.binary {
			return "v0.1.7", nil // the installed one
		}
		probed = true
		return "v0.1.8", nil
	}
	rel, _, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	err = u.Apply(context.Background(), rel)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("Apply = %v, want a checksum error", err)
	}
	if probed {
		t.Error("a download that failed verification was executed")
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
	if l := f.leftovers(); len(l) != 0 {
		t.Errorf("left beside the binary: %v", l)
	}
	if st, _ := LoadState(u.StateDir); st == nil || st.Result != ResultFailed || st.Error == "" {
		t.Errorf("state: %+v", st)
	}
}

func TestBinaryThatDoesNotRunIsNotInstalled(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	for name, probe := range map[string]func(context.Context, string) (string, error){
		"fails":         func(context.Context, string) (string, error) { return "", errors.New("exec format error") },
		"wrong version": func(context.Context, string) (string, error) { return "v0.1.6", nil },
	} {
		u.Probe = probe
		rel, _, _ := u.Check(context.Background())
		if err := u.Apply(context.Background(), rel); err == nil {
			t.Errorf("%s: installed", name)
		}
		if got := f.installed(); got != "old agent" {
			t.Fatalf("%s: binary is %q", name, got)
		}
		if l := f.leftovers(); len(l) != 0 {
			t.Errorf("%s: left beside the binary: %v", name, l)
		}
	}
}

func TestNoDowngrade(t *testing.T) {
	for _, current := range []string{"v0.1.8", "v0.2.0", "dev"} {
		f := newFixture(t, "v0.1.8")
		u := f.updater(current)
		rel, newer, err := u.Check(context.Background())
		if err != nil || newer {
			t.Fatalf("%s: Check newer=%v err=%v", current, newer, err)
		}
		if err := u.Apply(context.Background(), rel); !errors.Is(err, ErrDowngrade) {
			t.Errorf("%s: Apply = %v, want a refusal", current, err)
		}
		if f.download.Load() != 0 {
			t.Errorf("%s: downloaded anyway", current)
		}
		if got := f.installed(); got != "old agent" {
			t.Fatalf("%s: binary is %q", current, got)
		}
	}
}

func TestServerWithoutThisPlatform(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	u.GOARCH = "riscv64"
	if _, _, err := u.Check(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("Check = %v", err)
	}
}

func TestRunWaitsForAQuietMoment(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var asked atomic.Int32
	busy := func() Hold {
		if asked.Add(1) < 4 {
			if f.download.Load() != 0 {
				t.Error("downloaded while a turn was running")
			}
			return Hold{Turns: 1}
		}
		return Hold{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, Poll: 5 * time.Millisecond})
	if rel == nil || rel.Version != "v0.1.8" {
		t.Fatalf("Run = %+v", rel)
	}
	if asked.Load() < 4 {
		t.Errorf("busy asked %d times", asked.Load())
	}
	if got := f.installed(); got != "new agent v0.1.8" {
		t.Fatalf("binary is %q", got)
	}
}

// A session waiting on the person holds an update back past MaxWait: the decision is theirs,
// and the agent that asked goes with the process. What it waits for is in update.json.
func TestRunWaitsForPeopleBeyondTheCap(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var asked atomic.Int32
	var seen atomic.Value
	busy := func() Hold {
		if st, err := LoadState(u.StateDir); err == nil && st.Waiting != "" {
			seen.Store(st.Waiting + " for " + st.WaitingFor)
		}
		if asked.Add(1) < 20 {
			if f.download.Load() != 0 {
				t.Error("downloaded while a session needed the person")
			}
			return Hold{NeedYou: 2, Turns: 1}
		}
		return Hold{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: time.Nanosecond, Poll: 2 * time.Millisecond})
	if rel == nil || rel.Version != "v0.1.8" || f.installed() != "new agent v0.1.8" {
		t.Fatalf("Run = %+v, binary %q", rel, f.installed())
	}
	if asked.Load() < 20 {
		t.Errorf("went ahead after asking %d times, with sessions still waiting on the person", asked.Load())
	}
	if got, _ := seen.Load().(string); got != "2 sessions need you and 1 turn running for v0.1.8" {
		t.Errorf("update.json said it was waiting on %q", got)
	}
	if st, _ := LoadState(u.StateDir); st.Waiting != "" || st.WaitingFor != "" {
		t.Errorf("still waiting after the update: %+v", st)
	}
}

// Running turns hold an update back only up to MaxWait: they are picked up after a restart.
func TestRunWaitsForTurnsUpToTheCap(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	busy := func() Hold { return Hold{Turns: 3} }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: 20 * time.Millisecond, Poll: 2 * time.Millisecond})
	if rel == nil || f.installed() != "new agent v0.1.8" {
		t.Fatalf("Run = %+v, binary %q", rel, f.installed())
	}
}

// A background shell or sub-agent holds an update back like a running turn, even with no turn
// running: a restart would stop it mid-work.
func TestRunWaitsForBackgroundTasks(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var asked atomic.Int32
	var seen atomic.Value
	busy := func() Hold {
		if st, err := LoadState(u.StateDir); err == nil && st.Waiting != "" {
			seen.Store(st.Waiting)
		}
		if asked.Add(1) < 4 {
			if f.download.Load() != 0 {
				t.Error("downloaded while a background task was running")
			}
			return Hold{Background: 2}
		}
		return Hold{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, Poll: 5 * time.Millisecond})
	if rel == nil || f.installed() != "new agent v0.1.8" {
		t.Fatalf("Run = %+v, binary %q", rel, f.installed())
	}
	if asked.Load() < 4 {
		t.Errorf("went ahead after asking %d times, with background tasks still running", asked.Load())
	}
	if got, _ := seen.Load().(string); got != "2 background tasks running" {
		t.Errorf("update.json said it was waiting on %q", got)
	}
}

// A background task that never ends holds an update back only up to MaxWait, and the log says
// the update went ahead anyway.
func TestRunWaitsForBackgroundTasksUpToTheCap(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var logged strings.Builder
	var mu sync.Mutex
	u.Logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&logged, format+"\n", args...)
	}
	busy := func() Hold { return Hold{Background: 1} }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: 20 * time.Millisecond, Poll: 2 * time.Millisecond})
	if rel == nil || f.installed() != "new agent v0.1.8" {
		t.Fatalf("Run = %+v, binary %q", rel, f.installed())
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(logged.String(), "installing v0.1.8 although 1 background task running: waited 20ms") {
		t.Errorf("log does not say the cap was hit:\n%s", logged.String())
	}
}

// A request opened while the release downloaded still holds the restart back.
func TestRunChecksAgainAfterInstalling(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var after atomic.Int32
	busy := func() Hold {
		if f.download.Load() == 0 {
			return Hold{}
		}
		if after.Add(1) < 5 {
			return Hold{NeedYou: 1}
		}
		return Hold{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: time.Nanosecond, Poll: 2 * time.Millisecond})
	if rel == nil || after.Load() < 5 {
		t.Fatalf("Run = %+v after asking %d times once installed", rel, after.Load())
	}
}

// logs collects an updater's log lines.
type logs struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logs) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(&l.b, format+"\n", args...)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Issue 421: the pin moves on while a background task holds the update back. When the wait
// reaches its cap, what is offered then is installed, not the release first offered (whose
// SHA256SUMS the newer binary would fail).
func TestRunInstallsTheOfferOfTheMomentAfterTheCap(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var log logs
	u.Logf = log.logf
	var asked atomic.Int32
	busy := func() Hold {
		if asked.Add(1) == 2 {
			f.publish("v0.1.9")
		}
		return Hold{Background: 2}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: 20 * time.Millisecond, Poll: 2 * time.Millisecond})
	if rel == nil || rel.Version != "v0.1.9" || f.installed() != "new agent v0.1.9" {
		t.Fatalf("Run = %+v, binary %q\n%s", rel, f.installed(), log.String())
	}
	if n := f.download.Load(); n != 1 {
		t.Errorf("downloaded %d times", n)
	}
	got := log.String()
	if !strings.Contains(got, "the offer changed while waiting: v0.1.8 is now v0.1.9") || strings.Contains(got, "checksum") {
		t.Errorf("log:\n%s", got)
	}
	if st, _ := LoadState(u.StateDir); st.Pending == nil || st.Pending.Version != "v0.1.9" || st.Waiting != "" {
		t.Errorf("state: %+v", st)
	}
}

// The same when the machine goes quiet before the cap.
func TestRunInstallsTheOfferOfTheMomentWhenQuiet(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var asked atomic.Int32
	busy := func() Hold {
		switch n := asked.Add(1); {
		case n == 2:
			f.publish("v0.1.9")
		case n > 4:
			return Hold{}
		}
		return Hold{Turns: 1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, Poll: 2 * time.Millisecond})
	if rel == nil || rel.Version != "v0.1.9" || f.installed() != "new agent v0.1.9" {
		t.Fatalf("Run = %+v, binary %q", rel, f.installed())
	}
}

// An offer taken back while the update waits (the pin set back to the running version) is not
// installed, and nothing is downloaded.
func TestRunDropsAWithdrawnOffer(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var log logs
	u.Logf = log.logf
	var asked atomic.Int32
	busy := func() Hold {
		if asked.Add(1) == 2 {
			f.publish("v0.1.7")
		}
		return Hold{Background: 1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if rel := u.Run(ctx, Loop{Every: time.Hour, Busy: busy, MaxWait: 20 * time.Millisecond, Poll: 2 * time.Millisecond}); rel != nil {
		t.Fatalf("Run = %+v", rel)
	}
	if n := f.download.Load(); n != 0 || f.installed() != "old agent" {
		t.Fatalf("downloaded %d times, binary %q", n, f.installed())
	}
	if got := log.String(); !strings.Contains(got, "v0.1.8 is no longer offered (the server source offers v0.1.7): not installing it") {
		t.Errorf("log:\n%s", got)
	}
	if st, _ := LoadState(u.StateDir); st.Result != ResultCurrent || st.Latest != "v0.1.7" || st.Waiting != "" {
		t.Errorf("state: %+v", st)
	}
}

// While an update waits on the person, the offer is read again every check: update.json names
// the release waiting now, and one taken back ends the wait.
func TestRunFollowsTheOfferWhileWaiting(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var asked atomic.Int32
	var sawNew, sawCleared atomic.Bool
	busy := func() Hold {
		st, _ := LoadState(u.StateDir)
		switch n := asked.Add(1); {
		case n == 2:
			f.publish("v0.1.9")
		case st != nil && st.WaitingFor == "v0.1.9" && !sawNew.Load():
			sawNew.Store(true)
			f.publish("v0.1.7")
		}
		return Hold{NeedYou: 1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan *Release, 1)
	go func() {
		done <- u.Run(ctx, Loop{Every: 20 * time.Millisecond, Busy: busy, MaxWait: time.Nanosecond, Poll: 2 * time.Millisecond})
	}()
	for !sawCleared.Load() && ctx.Err() == nil {
		if st, _ := LoadState(u.StateDir); sawNew.Load() && st != nil && st.WaitingFor == "" && st.Latest == "v0.1.7" {
			sawCleared.Store(true)
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if rel := <-done; rel != nil {
		t.Fatalf("Run = %+v", rel)
	}
	if !sawNew.Load() || !sawCleared.Load() {
		t.Fatalf("followed the new offer: %v, cleared the wait once it was withdrawn: %v", sawNew.Load(), sawCleared.Load())
	}
	if n := f.download.Load(); n != 0 || f.installed() != "old agent" {
		t.Fatalf("downloaded %d times, binary %q", n, f.installed())
	}
}

// The offer moves on between the last check and the download: the bytes are the new release's
// and fail the old SHA256SUMS. The loop reads the offer once more and installs that.
func TestRunReadsTheOfferAgainAfterAChecksumMismatch(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	var log logs
	u.Logf = log.logf
	f.onDownload = func() { f.publish("v0.1.9") }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rel := u.Run(ctx, Loop{Every: time.Hour})
	if rel == nil || rel.Version != "v0.1.9" || f.installed() != "new agent v0.1.9" {
		t.Fatalf("Run = %+v, binary %q\n%s", rel, f.installed(), log.String())
	}
	if n := f.download.Load(); n != 2 {
		t.Errorf("downloaded %d times", n)
	}
	if got := log.String(); !strings.Contains(got, "the offer changed during the download of v0.1.8: installing v0.1.9 instead") {
		t.Errorf("log:\n%s", got)
	}
}

// A download that fails the checksum of an offer that has not moved is not fetched again.
func TestRunDoesNotRetryARealChecksumMismatch(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	f.body = []byte("tampered with")
	u := f.updater("v0.1.7")
	var log logs
	u.Logf = log.logf
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if rel := u.Run(ctx, Loop{Every: time.Hour}); rel != nil {
		t.Fatalf("Run = %+v", rel)
	}
	if n := f.download.Load(); n != 1 || f.installed() != "old agent" {
		t.Fatalf("downloaded %d times, binary %q", n, f.installed())
	}
	if got := log.String(); !strings.Contains(got, "v0.1.8 not installed: checksum mismatch") {
		t.Errorf("log:\n%s", got)
	}
}

func TestHoldSaysWhatIsHeldUp(t *testing.T) {
	for h, want := range map[Hold]string{
		{}:                        "",
		{NeedYou: 1}:              "1 session needs you",
		{NeedYou: 2}:              "2 sessions need you",
		{Turns: 1}:                "1 turn running",
		{Turns: 2, NeedYou: 1}:    "1 session needs you and 2 turns running",
		{Background: 1}:           "1 background task running",
		{Turns: 1, Background: 3}: "1 turn running and 3 background tasks running",
	} {
		if got := h.String(); got != want {
			t.Errorf("%+v = %q, want %q", h, got, want)
		}
	}
}

func TestRunStopsWithTheAgent(t *testing.T) {
	f := newFixture(t, "v0.1.7") // nothing newer
	u := f.updater("v0.1.7")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *Release, 1)
	go func() { done <- u.Run(ctx, Loop{Every: 5 * time.Millisecond}) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case rel := <-done:
		if rel != nil {
			t.Fatalf("Run = %+v", rel)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
}

func TestParseSums(t *testing.T) {
	a, b := digest([]byte("a")), digest([]byte("b"))
	sums, err := ParseSums(strings.NewReader(a + "  outpost-host-linux-amd64\n" + strings.ToUpper(b) + " *outpost-linux-amd64\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if sums["outpost-host-linux-amd64"] != a || sums["outpost-linux-amd64"] != b {
		t.Fatalf("%v", sums)
	}
	if _, err := ParseSums(strings.NewReader("nothex  file\n")); err == nil {
		t.Error("a bad digest was accepted")
	}
}

func TestGitHubSource(t *testing.T) {
	body := []byte("agent from github")
	var srv *httptest.Server
	// Where GitHub keeps the bytes: another host, which must never see the token.
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token followed the redirect to storage")
		}
		w.Write(body)
	}))
	defer storage.Close()
	mux := http.NewServeMux()
	auth := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer s3cret" }
	mux.HandleFunc("GET /repos/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			http.NotFound(w, r) // what GitHub says about a private repository
			return
		}
		fmt.Fprintf(w, `{"tag_name":"v0.3.1","assets":[
			{"name":"outpost-host-darwin-arm64","url":"%[1]s/assets/1"},
			{"name":"SHA256SUMS","url":"%[1]s/assets/2"},
			{"name":"SHA256SUMS.sig","url":"%[1]s/assets/3"}]}`, srv.URL)
	})
	key := testKey(t)
	sums := []byte(digest(body) + "  outpost-host-darwin-arm64\n")
	mux.HandleFunc("GET /assets/3", func(w http.ResponseWriter, r *http.Request) {
		w.Write(Sign(key, "v0.3.1", sums))
	})
	mux.HandleFunc("GET /assets/1", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) || r.Header.Get("Accept") != "application/octet-stream" {
			http.NotFound(w, r)
			return
		}
		// Loopback hosts differ by port, which is a different host to the redirect rules.
		http.Redirect(w, r, strings.Replace(storage.URL, "127.0.0.1", "localhost", 1)+"/blob", http.StatusFound)
	})
	mux.HandleFunc("GET /assets/2", func(w http.ResponseWriter, r *http.Request) {
		w.Write(sums)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	binary := filepath.Join(t.TempDir(), "outpost-host")
	os.WriteFile(binary, []byte("old agent"), 0o755)
	src := &GitHubSource{Repo: "o/r", Token: "s3cret", API: srv.URL, HTTP: Client(), UserAgent: "test"}
	u := &Updater{Current: "v0.3.0", Binary: binary, GOOS: "darwin", GOARCH: "arm64", Source: src, Keys: []ReleaseKey{{"current", pub(key)}},
		// The installed binary is the old version; the download is the new one.
		Probe: func(_ context.Context, path string) (string, error) {
			return map[bool]string{true: "v0.3.0", false: "v0.3.1"}[path == binary], nil
		}}
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %+v, %v, %v", rel, newer, err)
	}
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); string(got) != string(body) {
		t.Fatalf("binary is %q", got)
	}

	// Without a token a private repository has no releases, and the error says what to do.
	src.Token = ""
	_, _, err = u.Check(context.Background())
	if !errors.Is(err, ErrNoRelease) || !strings.Contains(err.Error(), "token") {
		t.Fatalf("Check without a token = %v", err)
	}
	if strings.Contains(fmt.Sprint(err), "s3cret") {
		t.Error("the token is in an error")
	}
}

func TestFromEnv(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "github-token"), []byte("from-file\n"), 0o600)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	src, err := FromEnv(env(nil), "https://outpost.example", dir, "t")
	if err != nil || src.Name() != "server" {
		t.Fatalf("default source = %v, %v", src, err)
	}
	src, err = FromEnv(env(map[string]string{EnvSource: "github"}), "", dir, "t")
	if err != nil {
		t.Fatal(err)
	}
	if g := src.(*GitHubSource); g.Repo != DefaultRepo || g.Token != "from-file" {
		t.Fatalf("github source = %+v", g)
	}
	if _, err := FromEnv(env(map[string]string{EnvSource: "github", EnvRepo: "../x"}), "", dir, "t"); err == nil {
		t.Error("a bad repository name was accepted")
	}
	if _, err := FromEnv(env(map[string]string{EnvSource: "ftp"}), "https://outpost.example", dir, "t"); err == nil {
		t.Error("an unknown source was accepted")
	}
	if _, err := FromEnv(env(nil), "", dir, "t"); err == nil {
		t.Error("the server source needs a server")
	}
}

func TestServerSourceIdentifiesTheMachine(t *testing.T) {
	f := newFixture(t, "v0.1.2")
	var mu sync.Mutex
	seen := map[string]string{}
	inner := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("X-Device-Id") + " " + r.Header.Get("Authorization")
		mu.Unlock()
		inner.ServeHTTP(w, r)
	})
	u := f.updater("v0.1.1")
	src := u.Source.(*ServerSource)
	src.DeviceID = "box1"
	src.Token = func(context.Context) (string, error) { return "tok", nil }
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v %v", newer, err)
	}
	// The download can come hours after the check: it carries a token fetched for it.
	src.Token = func(context.Context) (string, error) { return "tok2", nil }
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	// Every request of the check and the download says which machine asks: the server picks
	// the release from it, so all of them must agree.
	mu.Lock()
	for path, want := range map[string]string{"/api/v1/agent/latest": "box1 Bearer tok", "/download/SHA256SUMS": "box1 Bearer tok",
		"/download/SHA256SUMS.sig": "box1 Bearer tok", "/download/outpost-host-linux-amd64": "box1 Bearer tok2"} {
		if seen[path] != want {
			t.Errorf("%s: %q, want %q", path, seen[path], want)
		}
	}
	mu.Unlock()

	// Without a token the check goes ahead anonymously.
	src.Token = func(context.Context) (string, error) { return "", errors.New("signed out") }
	if _, _, err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["/api/v1/agent/latest"] != " " {
		t.Errorf("a failed token still identified the machine: %q", seen["/api/v1/agent/latest"])
	}
}
