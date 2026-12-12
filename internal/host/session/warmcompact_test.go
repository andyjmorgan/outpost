//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"strings"
	"testing"
	"time"
)

func TestWarmCompactionDecision(t *testing.T) {
	ok := compactDecision{capable: true, named: true, idle: true, sameTurn: true, scheduleOn: true, used: compactMin}
	if reason := ok.skip(); reason != "" {
		t.Fatalf("a large, quiet conversation was skipped: %s", reason)
	}
	for name, change := range map[string]func(*compactDecision){
		"harness cannot":     func(d *compactDecision) { d.capable = false },
		"ordinary session":   func(d *compactDecision) { d.named = false },
		"schedule unticked":  func(d *compactDecision) { d.scheduleOn = false },
		"busy or waiting":    func(d *compactDecision) { d.idle = false },
		"conversation moved": func(d *compactDecision) { d.sameTurn = false },
		"small conversation": func(d *compactDecision) { d.used = compactMin - 1 },
	} {
		d := ok
		change(&d)
		if d.skip() == "" {
			t.Errorf("%s: compacted anyway", name)
		}
	}
}

// After a run its schedule marked, the host sends the harness's compact command once the settle
// time has passed. A schedule that is not marked sends nothing.
func TestAMarkedScheduledRunIsCompactedAfterward(t *testing.T) {
	oldSettle, oldMin := compactSettle, compactMin
	compactSettle, compactMin = 20*time.Millisecond, 0
	t.Cleanup(func() { compactSettle, compactMin = oldSettle, oldMin })

	for _, tc := range []struct {
		name   string
		ticked bool
		want   bool
	}{
		{"ticked", true, true},
		{"not ticked", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			r.fake.compact = "/compact"
			const id = "nightly"
			newAgent(t, r, id)
			tm := timers{}
			r.svc.ChangeWake = tm.change
			r.svc.CanWake = func(string) bool { return true }
			anchor := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Second)
			def := AgentSchedule{Kind: "interval", At: anchor.Format(time.RFC3339Nano), Hours: 24, Task: "nightly run", CompactAfter: tc.ticked}
			if _, err := r.svc.schedule(r.ctx, id, &scheduleEdit{Schedule: &def}, "delegate"); err != nil {
				t.Fatal(err)
			}
			row, _ := r.store.loadSchedule(r.ctx, scheduleBySession, id)
			if _, err := r.store.db.Exec("UPDATE agent_schedules SET due_at=? WHERE token=?", ts(time.Now().Add(-time.Minute)), row.token); err != nil {
				t.Fatal(err)
			}
			if err := r.svc.DeliverWake(r.ctx, row.token); err != nil {
				t.Fatal(err)
			}
			rt := r.untilCalls(1)
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
			r.until(id, "the run to end", func(s *Session) bool { return s.Status == StatusIdle })
			if !tc.want {
				time.Sleep(10 * compactSettle)
				if calls := rt.Calls(); len(calls) != 1 {
					t.Fatalf("compacted anyway: %q", calls)
				}
				return
			}
			calls := r.untilCalls(2).Calls()
			if !strings.HasPrefix(calls[1], "start:/compact ") {
				t.Fatalf("second call = %q, want the compact command", calls[1])
			}
			// The compaction's own end arms nothing more.
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
			r.until(id, "the compaction to end", func(s *Session) bool { return s.Status == StatusIdle })
			time.Sleep(10 * compactSettle)
			if calls := rt.Calls(); len(calls) != 2 {
				t.Fatalf("compacted twice: %q", calls)
			}
		})
	}
}
