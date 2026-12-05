//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"path/filepath"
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
			if turns, needYou, _ := r.svc.Busy(r.ctx); turns != 1 || needYou != 0 {
				t.Fatalf("a running turn counts as %d turns, %d needing you", turns, needYou)
			}
			rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-1", Kind: kind, Title: "Wait for me",
				Options: []Option{{Decision: "accept", Label: "Yes"}}}}
			r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
			if turns, needYou, _ := r.svc.Busy(r.ctx); turns != 0 || needYou != 1 {
				t.Fatalf("a %s counts as %d turns, %d needing you", kind, turns, needYou)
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
	if turns, needYou := Busy(sessions); turns != 2 || needYou != 2 {
		t.Fatalf("Busy = %d turns, %d needing you; want 2, 2", turns, needYou)
	}
}

// `outpost-host update` reads the store the running agent keeps open.
func TestBusyInReadsTheStore(t *testing.T) {
	ctx := context.Background()
	if turns, needYou, err := BusyIn(ctx, filepath.Join(t.TempDir(), "none.db")); err != nil || turns != 0 || needYou != 0 {
		t.Fatalf("no store: %d, %d, %v", turns, needYou, err)
	}
	path := filepath.Join(t.TempDir(), "sessions.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	if _, err := st.Commit(ctx, Write{Changes: []any{
		&Session{ID: "ses_a", Harness: "fake", Cwd: "/w", Mode: ModeAsk, Status: StatusWaiting, PendingRequest: &PendingRef{ID: "req", Kind: "plan"},
			BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now},
		&Session{ID: "ses_b", Harness: "fake", Cwd: "/w", Mode: ModeAsk, Status: StatusRunning, BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now},
	}}); err != nil {
		t.Fatal(err)
	}
	if turns, needYou, err := BusyIn(ctx, path); err != nil || turns != 1 || needYou != 1 {
		t.Fatalf("BusyIn = %d turns, %d needing you, %v", turns, needYou, err)
	}
}
