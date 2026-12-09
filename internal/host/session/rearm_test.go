//go:build unix

package session

import (
	"testing"
	"time"
)

// What a device sets again on each connection is exactly what it registered: its wakes, its
// schedules and its reminders, at their times, and nothing it has withdrawn.
func TestPendingTimersAreTheOnesRegistered(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	newAgent(t, r, "agent")
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if _, err := r.svc.AddWake(r.ctx, "agent", at, "first", ""); err != nil {
		t.Fatal(err)
	}
	second, err := r.svc.AddWake(r.ctx, "agent", at.Add(time.Hour), "second", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.schedule(r.ctx, "agent", &scheduleEdit{Schedule: &AgentSchedule{Kind: "daily", Time: "09:00", Zone: "UTC"}}, "delegate"); err != nil {
		t.Fatal(err)
	}
	id := r.start("hello")
	r.must(r.cmd(id, "session.remind", map[string]any{"at": at.Add(2 * time.Hour)}))
	// A withdrawn wake is not set again.
	if _, err := r.svc.CancelWakes(r.ctx, "agent", second.ID); err != nil {
		t.Fatal(err)
	}

	got, err := r.svc.PendingTimers(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || len(got) != len(tm) {
		t.Fatalf("pending %v, registered %v", got, tm)
	}
	for token, at := range tm {
		if !got[token].Equal(at) {
			t.Fatalf("%s: pending %v, registered %v", token, got[token], at)
		}
	}
}
