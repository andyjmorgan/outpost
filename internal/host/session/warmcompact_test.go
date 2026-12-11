package session

import (
	"strings"
	"testing"
	"time"
)

func TestWarmCompactionDecision(t *testing.T) {
	now := time.Now()
	later := now.Add(23 * time.Hour)
	soon := now.Add(20 * time.Minute)
	ok := compactDecision{enabled: true, capable: true, named: true, idle: true, sameTurn: true, scheduleOn: true, nextRun: &later, used: compactMin, now: now}
	if reason := ok.skip(); reason != "" {
		t.Fatalf("a large, quiet conversation with its next run a day away was skipped: %s", reason)
	}
	for name, change := range map[string]func(*compactDecision){
		"switch off":          func(d *compactDecision) { d.enabled = false },
		"harness cannot":      func(d *compactDecision) { d.capable = false },
		"ordinary session":    func(d *compactDecision) { d.named = false },
		"schedule unticked":   func(d *compactDecision) { d.scheduleOn = false },
		"busy or waiting":     func(d *compactDecision) { d.idle = false },
		"conversation moved":  func(d *compactDecision) { d.sameTurn = false },
		"no next run":         func(d *compactDecision) { d.nextRun = nil },
		"next run still warm": func(d *compactDecision) { d.nextRun = &soon },
		"small conversation":  func(d *compactDecision) { d.used = compactMin - 1 },
	} {
		d := ok
		change(&d)
		if d.skip() == "" {
			t.Errorf("%s: compacted anyway", name)
		}
	}
}

// After a run its schedule marked, the host sends the harness's compact command once the settle
// time has passed; with the account's switch off, or after a run another schedule started, it
// sends nothing.
func TestAMarkedScheduledRunIsCompactedAfterward(t *testing.T) {
	oldSettle, oldMin := compactSettle, compactMin
	compactSettle, compactMin = 20*time.Millisecond, 0
	t.Cleanup(func() { compactSettle, compactMin = oldSettle, oldMin })

	for _, tc := range []struct {
		name             string
		switchOn, ticked bool
		want             bool
	}{
		{"ticked, switch on", true, true, true},
		{"ticked, switch off", false, true, false},
		{"not ticked", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			r.fake.compact = "/compact"
			const id = "nightly"
			newAgent(t, r, id)
			tm := timers{}
			r.svc.ChangeWake = tm.change
			r.svc.CanWake = func(string) bool { return true }
			r.svc.WarmCompaction = func() bool { return tc.switchOn }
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
