//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// removals records what the service asked git to remove, and answers with err.
type removals struct {
	mu    sync.Mutex
	paths []string
	err   error
}

func (m *removals) remove(_ context.Context, repo, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paths = append(m.paths, repo+" "+path)
	return m.err
}

func (m *removals) list() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.paths)
}

func tidyRig(t *testing.T) (*rig, *removals) {
	r := newRig(t, false)
	m := &removals{}
	r.svc.RemoveWorktree = m.remove
	return r, m
}

// seedSession writes a session as it would be after it ran: idle unless changed.
func (r *rig) seedSession(id, cwd string, change func(*Session)) {
	r.t.Helper()
	now := time.Now().UTC()
	sess := &Session{ID: id, Harness: "fake", Cwd: cwd, Mode: ModeFullAccess, Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now}
	if change != nil {
		change(sess)
	}
	r.seed([]any{sess})
}

func owned(path string) func(*Session) {
	return func(s *Session) {
		s.Git = &Git{Repo: "/repo", Branch: ptr("b"), Worktree: ptr(path)}
		s.OwnedWorktree = &wire.SessionOwnedWorktree{Repo: "/repo", Path: path, Branch: "b"}
	}
}

func completed(ago time.Duration) func(*Session) {
	return func(s *Session) { s.ArchivedAt = ptr(time.Now().UTC().Add(-ago)) }
}

func both(fs ...func(*Session)) func(*Session) {
	return func(s *Session) {
		for _, f := range fs {
			f(s)
		}
	}
}

// A worktree the machine made for a session is the session's own, and deleting the session
// removes it. A session started in a worktree a client made is not an owner, whatever its git
// field says, and deleting it touches no folder.
func TestDeletingASessionRemovesItsOwnWorktree(t *testing.T) {
	r, m := tidyRig(t)
	r.svc.Worktree = func(_ context.Context, folder, branch, _ string) (string, string, error) {
		return "/repo", "/repo/.claude/worktrees/" + branch, nil
	}
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": "ses-own", "harness": "fake", "cwd": "/repo", "worktree": map[string]any{"branch": "topic"}}))
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": "ses-claimed", "harness": "fake", "cwd": "/repo/.claude/worktrees/other",
		"git": map[string]any{"repo": "/repo", "branch": "other", "worktree": "/repo/.claude/worktrees/other"}}))
	own := r.sessionNow("ses-own").OwnedWorktree
	if own == nil || *own != (wire.SessionOwnedWorktree{Repo: "/repo", Path: "/repo/.claude/worktrees/topic", Branch: "topic"}) {
		t.Fatalf("owned worktree: %+v", own)
	}
	if r.sessionNow("ses-claimed").OwnedWorktree != nil {
		t.Fatal("a client's git field made the session an owner")
	}

	r.must(r.cmd("ses-claimed", "session.delete", nil))
	r.must(r.cmd("ses-own", "session.delete", nil))
	r.svc.tidyWorkers.Wait()
	if got := m.list(); !slices.Equal(got, []string{"/repo /repo/.claude/worktrees/topic"}) {
		t.Fatalf("removed %v", got)
	}
}

// A session is deleted whatever becomes of its worktree. The folder is left where it is while
// another session works in it, when the session was working, or when git refuses; the last
// session out of a shared worktree removes it.
func TestAWorktreeThatCannotGoIsLeftAndTheSessionDeleted(t *testing.T) {
	r, m := tidyRig(t)
	wt := "/repo/.claude/worktrees/b"
	r.seedSession("ses-a", wt, owned(wt))
	r.seedSession("ses-fork", wt+"/pkg", owned(wt))
	r.seedSession("ses-busy", "/repo/.claude/worktrees/busy", both(owned("/repo/.claude/worktrees/busy"), func(s *Session) { s.Status = StatusRunning }))
	r.seedSession("ses-task", "/repo/.claude/worktrees/task", both(owned("/repo/.claude/worktrees/task"), func(s *Session) {
		s.BackgroundTasks = []BackgroundTask{{ID: "t1", Kind: "command", Title: "dev server", Status: TaskRunning}}
	}))

	r.must(r.cmd("ses-a", "session.delete", nil))
	r.svc.tidyWorkers.Wait()
	if got := m.list(); len(got) != 0 {
		t.Fatalf("removed a worktree another session works in: %v", got)
	}
	r.must(r.cmd("ses-fork", "session.delete", nil))
	r.must(r.cmd("ses-busy", "session.delete", nil))
	r.must(r.cmd("ses-task", "session.delete", nil))
	r.svc.tidyWorkers.Wait()
	if got := m.list(); !slices.Equal(got, []string{"/repo " + wt}) {
		t.Fatalf("removed %v", got)
	}

	m.err = errors.New("fatal: contains modified or untracked files, use --force to delete it")
	r.seedSession("ses-dirty", "/repo/.claude/worktrees/dirty", owned("/repo/.claude/worktrees/dirty"))
	r.must(r.cmd("ses-dirty", "session.delete", nil))
	r.svc.tidyWorkers.Wait()
	for _, id := range []string{"ses-a", "ses-fork", "ses-busy", "ses-task", "ses-dirty"} {
		if s, _ := r.store.Session(r.ctx, id); s != nil {
			t.Fatalf("%s was not deleted", id)
		}
	}
}

// The setting is the account's, applied by a browser: a value it does not offer is refused,
// and an older revision than the machine holds changes nothing.
func TestTheTidySetting(t *testing.T) {
	r, _ := tidyRig(t)
	st, err := r.svc.TidyState(r.ctx)
	if err != nil || st.Days != 0 || st.Revision != 0 || st.ChangedAt != nil {
		t.Fatalf("a new machine: %+v %v", st, err)
	}
	if _, err := r.svc.SetTidy(r.ctx, wire.TidySetting{Days: 3, Revision: 1}); code(err) != "invalid" {
		t.Fatalf("3 days: %v", err)
	}
	st, err = r.svc.SetTidy(r.ctx, wire.TidySetting{Days: 30, Revision: 5})
	if err != nil || st.Days != 30 || st.Revision != 5 || st.ChangedAt == nil {
		t.Fatalf("30 days: %+v %v", st, err)
	}
	changed := *st.ChangedAt
	if st, _ = r.svc.SetTidy(r.ctx, wire.TidySetting{Days: 7, Revision: 4}); st.Days != 30 {
		t.Fatalf("an older revision applied: %+v", st)
	}
	if st, _ = r.svc.SetTidy(r.ctx, wire.TidySetting{Days: 30, Revision: 6}); st.Days != 30 || st.Revision != 6 || *st.ChangedAt != changed {
		t.Fatalf("the same days again moved the clock: %+v", st)
	}
}

// Once a day the machine deletes completed sessions older than the setting, a day after the
// setting changed at the soonest. Open sessions, named agents and newer completed ones stay,
// and a run is skipped when the clock went back.
func TestTheSweepDeletesCompletedSessionsThatAreDue(t *testing.T) {
	r, m := tidyRig(t)
	r.seedSession("ses-old", "/repo/.claude/worktrees/old", both(owned("/repo/.claude/worktrees/old"), completed(10*24*time.Hour)))
	r.seedSession("ses-new", "/work", completed(2*24*time.Hour))
	r.seedSession("ses-open", "/work", nil)
	r.seedSession("agent-1", "/home", both(completed(40*24*time.Hour), func(s *Session) { s.Agent = &AgentProfile{Job: "ops", Revision: "r1"} }))

	now := time.Now()
	if n, err := r.svc.Sweep(r.ctx, now); n != 0 || err != nil {
		t.Fatalf("with the setting off: %d %v", n, err)
	}
	if _, err := r.svc.SetTidy(r.ctx, wire.TidySetting{Days: 7, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if n, err := r.svc.Sweep(r.ctx, now.Add(time.Hour)); n != 0 || err != nil {
		t.Fatalf("within a day of the setting changing: %d %v", n, err)
	}
	n, err := r.svc.Sweep(r.ctx, now.Add(25*time.Hour))
	if n != 1 || err != nil {
		t.Fatalf("a day later: %d %v", n, err)
	}
	r.svc.tidyWorkers.Wait()
	if s, _ := r.store.Session(r.ctx, "ses-old"); s != nil {
		t.Fatal("the due session is still there")
	}
	for _, id := range []string{"ses-new", "ses-open", "agent-1"} {
		if s, _ := r.store.Session(r.ctx, id); s == nil {
			t.Fatalf("%s was deleted", id)
		}
	}
	if got := m.list(); !slices.Equal(got, []string{"/repo /repo/.claude/worktrees/old"}) {
		t.Fatalf("removed %v", got)
	}
	st, _ := r.svc.TidyState(r.ctx)
	if st.LastRun == nil || st.LastRun.Deleted != 1 {
		t.Fatalf("last run: %+v", st.LastRun)
	}

	// The clock went back past the last run: nothing is judged due.
	r.seedSession("ses-older", "/work", completed(60*24*time.Hour))
	if n, _ := r.svc.Sweep(r.ctx, now); n != 0 {
		t.Fatalf("with the clock gone back: deleted %d", n)
	}
	if s, _ := r.store.Session(r.ctx, "ses-older"); s == nil {
		t.Fatal("deleted with the clock gone back")
	}
}

// Reopening resets the clock: a session reopened after the sweep read the list is not deleted.
func TestTheSweepSparesASessionReopenedMeanwhile(t *testing.T) {
	r, _ := tidyRig(t)
	r.seedSession("ses-1", "/work", completed(time.Hour))
	before := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := r.cmd("ses-1", "session.delete", map[string]any{"ifCompletedBy": before}); code(err) != "conflict" {
		t.Fatalf("completed after the time given: %v", err)
	}
	r.must(r.cmd("ses-1", "session.archive", map[string]any{"archived": false}))
	if _, err := r.cmd("ses-1", "session.delete", map[string]any{"ifCompletedBy": time.Now().UTC()}); code(err) != "conflict" {
		t.Fatalf("reopened: %v", err)
	}
	if s, _ := r.store.Session(r.ctx, "ses-1"); s == nil {
		t.Fatal("deleted")
	}
}

// Sessions from before the machine recorded its worktrees are given theirs once, when git
// agrees the folder is a worktree the machine made on the session's branch.
func TestOlderSessionsAreGivenTheirWorktreesOnce(t *testing.T) {
	r, _ := tidyRig(t)
	git := func(path, branch string) func(*Session) {
		return func(s *Session) { s.Git = &Git{Repo: "/repo", Branch: ptr(branch), Worktree: ptr(path)} }
	}
	r.seedSession("ses-made", "/repo/.claude/worktrees/b", git("/repo/.claude/worktrees/b", "b"))
	r.seedSession("ses-other-tool", "/repo/.claude/worktrees/agent-1", git("/repo/.claude/worktrees/agent-1", "x"))
	r.seedSession("ses-main", "/repo", git("/repo", "main"))
	asked := 0
	r.svc.IsOwnWorktree = func(_ context.Context, repo, path, branch string) bool {
		asked++
		return repo == "/repo" && path == "/repo/.claude/worktrees/b" && branch == "b"
	}
	r.svc.backfillOwned(r.ctx)
	if got := r.sessionNow("ses-made").OwnedWorktree; got == nil || got.Path != "/repo/.claude/worktrees/b" {
		t.Fatalf("ses-made: %+v", got)
	}
	for _, id := range []string{"ses-other-tool", "ses-main"} {
		if r.sessionNow(id).OwnedWorktree != nil {
			t.Fatalf("%s was given a worktree", id)
		}
	}
	was := asked
	r.svc.backfillOwned(r.ctx)
	if asked != was {
		t.Fatal("the backfill ran twice")
	}
}
