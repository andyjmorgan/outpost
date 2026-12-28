//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requestKinds are every kind of request a harness can open.
var requestKinds = []string{"command", "file_change", "tool", "question", "elicitation", "plan"}

// Every kind of request holds a restart back as a session that needs the person, not as a
// running turn: an update waits for those however long they take.
func TestEveryRequestKindHoldsARestart(t *testing.T) {
	for _, kind := range requestKinds {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, false)
			id := r.start("work")
			rt := r.runtimeOf(r.fake, id)
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
			if a, _ := r.svc.Busy(r.ctx); a.Turns != 1 || a.NeedYou != 0 {
				t.Fatalf("a running turn counts as %+v", a)
			}
			rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-1", Kind: kind, Title: "Wait for me",
				Options: []Option{{Decision: "accept", Label: "Yes"}}}}
			r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
			if a, _ := r.svc.Busy(r.ctx); a.Turns != 0 || a.NeedYou != 1 {
				t.Fatalf("a %s counts as %+v", kind, a)
			}
		})
	}
}

func TestBusyCountsEachSessionOnce(t *testing.T) {
	ref := &PendingRef{ID: "req", Kind: "question"}
	sessions := []*Session{
		{Status: StatusIdle},
		{Status: StatusFailed},
		{Status: StatusStarting},
		{Status: StatusRunning},
		{Status: StatusWaiting, PendingRequest: ref},
		// A request left open on a session whose turn is over (a question after a restart).
		{Status: StatusIdle, PendingRequest: ref},
	}
	if a := Busy(sessions); a != (Activity{Turns: 2, NeedYou: 2}) {
		t.Fatalf("Busy = %+v; want 2 turns, 2 needing you", a)
	}
}

// A background shell or sub-agent holds a restart back even when its session is idle, and
// counts beside a turn when one runs too.
func TestBusyCountsBackgroundTasks(t *testing.T) {
	two := []BackgroundTask{{ID: "sh-1", Status: TaskRunning}, {ID: "agent-1", Status: TaskRunning}}
	if a := Busy([]*Session{{Status: StatusIdle, BackgroundTasks: two}}); a != (Activity{Background: 2}) {
		t.Fatalf("an idle session with background tasks = %+v", a)
	}
	sessions := []*Session{
		{Status: StatusRunning, BackgroundTasks: two[:1]},
		{Status: StatusIdle, BackgroundTasks: []BackgroundTask{}},
	}
	if a := Busy(sessions); a != (Activity{Turns: 1, Background: 1}) {
		t.Fatalf("Busy = %+v", a)
	}
	// A completed session's list cannot be running: it must not hold every update for hours.
	done := time.Now()
	if a := Busy([]*Session{{Status: StatusIdle, ArchivedAt: &done, BackgroundTasks: two}}); a != (Activity{}) {
		t.Fatalf("a completed session with stale background tasks = %+v", a)
	}
}

// `outpost-host update` reads the store the running agent keeps open.
func TestBusyInReadsTheStore(t *testing.T) {
	ctx := context.Background()
	if a, names, err := BusyIn(ctx, filepath.Join(t.TempDir(), "none.db")); err != nil || a != (Activity{}) || len(names) != 0 {
		t.Fatalf("no store: %+v, %v", a, err)
	}
	path := filepath.Join(t.TempDir(), "sessions.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	librarian := "Librarian"
	if _, err := st.Commit(ctx, Write{Changes: []any{
		&Session{ID: "ses_a", Harness: "fake", Cwd: "/w", Mode: ModeAsk, Status: StatusWaiting, PendingRequest: &PendingRef{ID: "req", Kind: "plan"},
			BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now},
		&Session{ID: "ses_b", Harness: "fake", Title: &librarian, Cwd: "/w", Mode: ModeAsk, Status: StatusRunning, BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now},
		&Session{ID: "ses_c", Harness: "fake", Cwd: "/w", Mode: ModeAsk, Status: StatusIdle,
			BackgroundTasks: []BackgroundTask{{ID: "sh-1", Status: TaskRunning}}, CreatedAt: now, UpdatedAt: now},
	}}); err != nil {
		t.Fatal(err)
	}
	a, names, err := BusyIn(ctx, path)
	if err != nil || a != (Activity{Turns: 1, NeedYou: 1, Background: 1}) {
		t.Fatalf("BusyIn = %+v, %v", a, err)
	}
	if got := strings.Join(names, ", "); got != "fake ses_a, Librarian, fake ses_c" {
		t.Fatalf("BusyIn names %q", got)
	}
}

// Updating a CLI waits while a session of that CLI is in a turn, waiting on the person or
// running a background task. Other CLIs' sessions and completed sessions do not hold it.
func TestHarnessBusyHoldsOnlyThatCLI(t *testing.T) {
	r := newRig(t, false)
	id := r.start("work")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	if busy, err := r.svc.HarnessBusy(r.ctx, "fake"); err != nil || busy {
		t.Fatalf("an idle session holds an update: %v %v", busy, err)
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	if busy, _ := r.svc.HarnessBusy(r.ctx, "fake"); !busy {
		t.Fatal("a running turn did not hold the update")
	}
	if busy, _ := r.svc.HarnessBusy(r.ctx, "codex"); busy {
		t.Fatal("another CLI's turn held the update")
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	if busy, _ := r.svc.HarnessBusy(r.ctx, "fake"); busy {
		t.Fatal("a finished turn still holds the update")
	}

	now := time.Now()
	for _, c := range []struct {
		name string
		sess Session
		want bool
	}{
		{"waiting on the person", Session{Harness: "claude", Status: StatusWaiting}, true},
		{"a pending request", Session{Harness: "claude", Status: StatusIdle, PendingRequest: &PendingRef{}}, true},
		{"starting", Session{Harness: "claude", Status: StatusStarting}, true},
		{"a background task", Session{Harness: "claude", Status: StatusIdle, BackgroundTasks: []BackgroundTask{{}}}, true},
		{"a completed session's leftover task", Session{Harness: "claude", Status: StatusIdle, ArchivedAt: &now, BackgroundTasks: []BackgroundTask{{}}}, false},
		{"idle", Session{Harness: "claude", Status: StatusIdle}, false},
		{"another CLI running", Session{Harness: "codex", Status: StatusRunning}, false},
	} {
		if got := HarnessBusy([]*Session{&c.sess}, "claude"); got != c.want {
			t.Errorf("%s: busy %v, want %v", c.name, got, c.want)
		}
	}
}
