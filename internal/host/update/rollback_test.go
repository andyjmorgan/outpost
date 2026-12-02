package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileVersion stands in for running "<path> version": the test binaries are text files.
func fileVersion(_ context.Context, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := string(b)
	for _, p := range []string{"new agent ", "old agent "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimPrefix(s, p), nil
		}
	}
	return "", errors.New("exec format error")
}

// updated is a machine just after an update from v0.1.7 to v0.1.8: the new binary in place, the
// old one beside it, and v0.1.8 on probation.
func updated(t *testing.T) (*fixture, *Updater) {
	f := newFixture(t, "v0.1.8")
	os.WriteFile(f.binary, []byte("old agent v0.1.7"), 0o755)
	u := f.updater("v0.1.7")
	u.Probe = fileVersion
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v, %v", newer, err)
	}
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	return f, u
}

func (f *fixture) guard(u *Updater) *Guard {
	return &Guard{StateDir: u.StateDir, Binary: f.binary, Current: "v0.1.8", Probe: fileVersion}
}

func TestRollbackWhenTheNewVersionKeepsCrashing(t *testing.T) {
	f, u := updated(t)
	// The service manager starts the new version, which dies before it connects, again and again.
	for i := 1; i <= DefaultMaxStarts; i++ {
		if f.guard(u).Start() {
			t.Fatalf("rolled back after %d starts", i)
		}
	}
	g := f.guard(u)
	if !g.Start() {
		t.Fatal("not rolled back after too many starts")
	}
	if got := f.installed(); got != "old agent v0.1.7" {
		t.Fatalf("binary is %q", got)
	}
	st, _ := LoadState(u.StateDir)
	if st.Pending != nil || st.Result != ResultRolledBack || st.RolledBack != "v0.1.8" || st.RolledBackTo != "v0.1.7" ||
		!strings.Contains(st.RollbackReason, "started 3 times without connecting") {
		t.Fatalf("state: %+v", st)
	}

	// The version put back does not take the same release again by itself...
	u.Current = "v0.1.7"
	if _, newer, err := u.Check(context.Background()); err != nil || newer {
		t.Fatalf("Check after a rollback = %v, %v", newer, err)
	}
	if st, _ := LoadState(u.StateDir); st.Result != ResultHeld {
		t.Errorf("result %q, want %q", st.Result, ResultHeld)
	}
	// ...but a person can ask for it.
	u.Retry = true
	if _, newer, err := u.Check(context.Background()); err != nil || !newer {
		t.Fatalf("Check with Retry = %v, %v", newer, err)
	}
}

func TestRollbackWhenTheNewVersionDoesNotConnect(t *testing.T) {
	f, u := updated(t)
	g := f.guard(u)
	if g.Start() || !g.Watching() {
		t.Fatal("the first start is on probation")
	}
	if !g.Fail("v0.1.8 did not connect within 5m0s of starting") {
		t.Fatal("not rolled back")
	}
	if got := f.installed(); got != "old agent v0.1.7" {
		t.Fatalf("binary is %q", got)
	}
	// It happens once.
	if g.Fail("again") {
		t.Error("rolled back twice")
	}
}

func TestAHealthyUpdateStays(t *testing.T) {
	f, u := updated(t)
	g := f.guard(u)
	g.Start()
	g.Healthy()
	if g.Fail("too late") {
		t.Error("rolled back after it connected")
	}
	if got := f.installed(); got != "new agent v0.1.8" {
		t.Fatalf("binary is %q", got)
	}
	st, _ := LoadState(u.StateDir)
	if st.Pending != nil || st.RolledBack != "" {
		t.Fatalf("state: %+v", st)
	}
	// Later starts are not on probation, however many there are.
	for range DefaultMaxStarts + 2 {
		if g := f.guard(u); g.Start() || g.Watching() {
			t.Fatal("on probation after it connected")
		}
	}
	// The previous binary is still there for a rollback by hand, which needs no network.
	f.srv.Close()
	back, err := Rollback(context.Background(), u.StateDir, f.binary, "v0.1.8", "by hand", fileVersion)
	if err != nil || back != "v0.1.7" {
		t.Fatalf("Rollback = %q, %v", back, err)
	}
	if got := f.installed(); got != "old agent v0.1.7" {
		t.Fatalf("binary is %q", got)
	}
	// Nothing left to go back to.
	if _, err := Rollback(context.Background(), u.StateDir, f.binary, "v0.1.7", "by hand", fileVersion); err == nil {
		t.Error("rolled back to the same version")
	}
}

func TestRollbackNeedsAWorkingPreviousBinary(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	dir := t.TempDir()
	if _, err := Rollback(context.Background(), dir, f.binary, "v0.1.8", "x", fileVersion); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("Rollback without a previous binary = %v", err)
	}
	os.WriteFile(PrevPath(f.binary), []byte("garbage"), 0o755)
	if _, err := Rollback(context.Background(), dir, f.binary, "v0.1.8", "x", fileVersion); err == nil {
		t.Fatal("put back a binary that does not run")
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
}

func TestAFailedRollbackStaysOnProbation(t *testing.T) {
	f, u := updated(t)
	os.WriteFile(PrevPath(f.binary), []byte("garbage"), 0o755)
	g := f.guard(u)
	g.Start()
	if g.Fail("did not connect") {
		t.Fatal("rolled back to a binary that does not run")
	}
	st, _ := LoadState(u.StateDir)
	if st.Pending == nil || st.Result != ResultFailed || !strings.Contains(st.Error, "rollback failed") {
		t.Fatalf("state: %+v", st)
	}
	// It still ends when the new version connects after all.
	g.Healthy()
	if st, _ := LoadState(u.StateDir); st.Pending != nil {
		t.Fatalf("pending: %+v", st.Pending)
	}
}

func TestProbationEndsWhenAnotherVersionRuns(t *testing.T) {
	f, u := updated(t)
	// v0.1.7 started just before v0.1.8 was put in place: v0.1.8 is still to be proven.
	g := &Guard{StateDir: u.StateDir, Binary: f.binary, Current: "v0.1.7", Probe: fileVersion}
	if g.Start() || g.Watching() {
		t.Fatal("v0.1.7 is not the version on probation")
	}
	if st, _ := LoadState(u.StateDir); st.Pending == nil || st.Pending.Version != "v0.1.8" {
		t.Fatalf("pending: %+v", st.Pending)
	}
	// v0.1.7 is back on disk (put back by hand): v0.1.8's probation is over.
	os.WriteFile(f.binary, []byte("old agent v0.1.7"), 0o755)
	if g.Start() || g.Watching() {
		t.Fatal("v0.1.7 is not the version on probation")
	}
	if st, _ := LoadState(u.StateDir); st.Pending != nil {
		t.Fatalf("pending: %+v", st.Pending)
	}
}

func TestInstallingTheSameReleaseAgainKeepsThePreviousBinary(t *testing.T) {
	// `outpost-host update --no-restart` installed v0.1.8; the service, still v0.1.7, finds it next.
	f, u := updated(t)
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v, %v", newer, err)
	}
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	if prev, _ := os.ReadFile(PrevPath(f.binary)); string(prev) != "old agent v0.1.7" {
		t.Fatalf("the previous binary is now %q", prev)
	}
	if st, _ := LoadState(u.StateDir); st.Pending == nil || st.Pending.From != "v0.1.7" {
		t.Fatalf("pending: %+v", st.Pending)
	}
}

func TestAnUpdateThatCannotBeRecordedIsNotInstalled(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	rel, _, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The state directory can no longer be written.
	os.Mkdir(filepath.Join(u.StateDir, "update.json.tmp"), 0o700)
	if err := u.Apply(context.Background(), rel); err == nil || !strings.Contains(err.Error(), "recording the update") {
		t.Fatalf("Apply = %v", err)
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
}

func TestApplyHonoursARollbackMadeAfterCheck(t *testing.T) {
	f := newFixture(t, "v0.1.8")
	u := f.updater("v0.1.7")
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v, %v", newer, err)
	}
	// While the service waited for a quiet moment, a person installed v0.1.8 and took it out again.
	ChangeState(u.StateDir, func(s *State) { s.RolledBack = "v0.1.8" })
	if err := u.Apply(context.Background(), rel); !errors.Is(err, ErrHeld) {
		t.Fatalf("Apply = %v, want it held back", err)
	}
	if f.download.Load() != 0 || f.installed() != "old agent" {
		t.Fatal("installed anyway")
	}
	u.Retry = true
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatalf("Apply with Retry = %v", err)
	}
}

func TestNoFurtherUpdateDuringProbation(t *testing.T) {
	f, u := updated(t)
	// v0.1.8 runs, on probation, and v0.1.9 comes out.
	f.version, f.body = "v0.1.9", []byte("new agent v0.1.9")
	f.signRelease()
	u.Current = "v0.1.8"
	g := f.guard(u)
	g.Start()
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v, %v", newer, err)
	}
	if err := u.Apply(context.Background(), rel); !errors.Is(err, ErrHeld) {
		t.Fatalf("Apply = %v, want it held back", err)
	}
	if prev, _ := os.ReadFile(PrevPath(f.binary)); string(prev) != "old agent v0.1.7" {
		t.Fatalf("the previous binary is now %q", prev)
	}
	if st, _ := LoadState(u.StateDir); st.Result != ResultHeld {
		t.Errorf("result %q", st.Result)
	}
	// Once v0.1.8 has connected, v0.1.9 goes in.
	g.Healthy()
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	if prev, _ := os.ReadFile(PrevPath(f.binary)); string(prev) != "new agent v0.1.8" {
		t.Fatalf("the previous binary is %q", prev)
	}
}

func TestAnInstalledVersionRunsBeforeANewerOne(t *testing.T) {
	// `outpost-host update --no-restart` installed v0.1.8 while v0.1.7 kept running; then v0.1.9 is out.
	f, u := updated(t)
	f.version, f.body = "v0.1.9", []byte("new agent v0.1.9")
	f.signRelease()
	rel, newer, err := u.Check(context.Background())
	if err != nil || !newer {
		t.Fatalf("Check = %v, %v", newer, err)
	}
	if err := u.Apply(context.Background(), rel); err != nil {
		t.Fatal(err)
	}
	// Nothing changed: the service restarts into v0.1.8, which has to prove itself first.
	if got := f.installed(); got != "new agent v0.1.8" {
		t.Fatalf("binary is %q", got)
	}
	if prev, _ := os.ReadFile(PrevPath(f.binary)); string(prev) != "old agent v0.1.7" {
		t.Fatalf("the previous binary is now %q", prev)
	}
}

func TestARollbackThatCannotBeRecordedDoesNotHappen(t *testing.T) {
	f, u := updated(t)
	os.Mkdir(filepath.Join(u.StateDir, "update.json.tmp"), 0o700)
	if _, err := Rollback(context.Background(), u.StateDir, f.binary, "v0.1.8", "x", fileVersion); err == nil {
		t.Fatal("rolled back without recording it")
	}
	if got := f.installed(); got != "new agent v0.1.8" {
		t.Fatalf("binary is %q", got)
	}
}
