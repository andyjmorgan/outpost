//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDailyScheduleFollowsLocalDates(t *testing.T) {
	daily := &AgentSchedule{Kind: "daily", Time: "01:30", Zone: "Europe/Dublin"}
	for _, tc := range []struct{ after, previous, want string }{
		{"2026-03-28T02:00:00Z", "", "2026-03-30T00:30:00Z"}, // the spring clock skips 01:30
		{"2026-10-24T02:00:00Z", "", "2026-10-25T00:30:00Z"}, // the first 01:30
		{"2026-10-25T00:50:00Z", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"},
		{"2026-12-01T10:00:00Z", "2026-10-25T00:30:00Z", "2026-12-02T01:30:00Z"},
	} {
		after, err := time.Parse(time.RFC3339, tc.after)
		if err != nil {
			t.Fatal(err)
		}
		var previous *time.Time
		if tc.previous != "" {
			prev, err := time.Parse(time.RFC3339, tc.previous)
			if err != nil {
				t.Fatal(err)
			}
			previous = &prev
		}
		at, err := nextOccurrence(daily, after, previous)
		if err != nil || at.Format(time.RFC3339) != tc.want {
			t.Errorf("next after %s = %v, %v; want %s", tc.after, at, err, tc.want)
		}
	}
	for _, invalid := range []AgentSchedule{
		{Kind: "daily", Time: "25:30", Zone: "UTC"}, {Kind: "daily", Time: "09:00", Zone: "wrong"},
		{Kind: "once", At: "2099-01-01T09:00:00Z"}, {Kind: "weekly"},
	} {
		if _, err := nextOccurrence(&invalid, time.Now(), nil); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestIntervalKeepsItsFirstRunAcrossDowntimeAndClockChanges(t *testing.T) {
	anchor := time.Date(2026, 10, 25, 0, 30, 0, 123456789, time.UTC)
	schedule := &AgentSchedule{Kind: "interval", At: anchor.Format(time.RFC3339Nano), Hours: 5}
	for _, tc := range []struct {
		after    time.Time
		previous *time.Time
		want     time.Time
	}{
		{anchor.Add(-time.Hour), nil, anchor},
		{anchor, &anchor, anchor.Add(5 * time.Hour)},
		{anchor.Add(50*time.Hour - time.Nanosecond), &anchor, anchor.Add(50 * time.Hour)},
		{anchor.Add(50 * time.Hour), &anchor, anchor.Add(55 * time.Hour)},
		{anchor.Add(51*time.Hour + 17*time.Minute), &anchor, anchor.Add(55 * time.Hour)},
	} {
		got, err := nextOccurrence(schedule, tc.after, tc.previous)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("after %v: got %v, %v; want %v", tc.after, got, err, tc.want)
		}
	}
	if _, err := nextOccurrence(schedule, anchor, nil); err == nil {
		t.Error("accepted a past first run for a new schedule")
	}
	for _, hours := range []int64{0, -1, 1 << 62} {
		schedule.Hours = hours
		if _, err := nextOccurrence(schedule, anchor.Add(-time.Hour), nil); err == nil {
			t.Errorf("accepted %d hours", hours)
		}
	}
}

func TestStandingScheduleSurvivesDowntimeAndTemporaryWakes(t *testing.T) {
	r := newRig(t, true)
	const id = "daily-report"
	_, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Ship Report", Job: "Report", Harness: "fake"}, "instructions")
	if err != nil {
		t.Fatal(err)
	}
	timers := map[string]time.Time{}
	var fail bool
	changeWake := func(_ context.Context, token string, at *time.Time) error {
		if fail {
			return errors.New("scheduler offline")
		}
		if at == nil {
			delete(timers, token)
		} else {
			timers[token] = *at
		}
		return nil
	}
	r.svc.ChangeWake = changeWake
	wakeAt := time.Now().UTC().Add(time.Hour)
	if _, err := r.svc.AddWake(r.ctx, id, wakeAt, "", ""); err != nil {
		t.Fatal(err)
	}
	daily := &AgentSchedule{Kind: "daily", Time: "09:00", Zone: "Europe/Dublin", Task: "  Review the last 24 hours.\nSummarize what shipped.\n"}
	save := func(def *AgentSchedule, rev *string) (ScheduleState, error) {
		return r.svc.schedule(r.ctx, id, &scheduleEdit{Schedule: def, Cancel: def == nil, Revision: rev}, "delegate")
	}
	state, err := save(daily, nil)
	if err != nil || len(state.Wakes) != 1 || !state.Wakes[0].At.Equal(wakeAt) || state.NextAt == nil || len(timers) != 2 {
		t.Fatalf("independent wake and schedule = %+v, timers=%d, %v", state, len(timers), err)
	}
	stale := "old-revision"
	if _, err := save(nil, &stale); err == nil {
		t.Fatal("stale editor could cancel the assignment")
	}
	if retry, err := save(daily, nil); err != nil || retry.Revision != state.Revision || len(timers) != 2 {
		t.Fatal("retry replaced schedule", err)
	}
	r.restart()
	r.svc.ChangeWake = changeWake
	r.svc.CanWake = func(key string) bool { return key == "delegate" }
	r.must(r.cmd(id, "turn.send", map[string]string{"text": "An in-flight assignment"}))
	r.untilCalls(1)
	row, err := r.store.loadSchedule(r.ctx, scheduleBySession, id)
	if err != nil || row == nil {
		t.Fatal("lost the assignment after restart", err)
	}
	if err := r.svc.DeliverWake(r.ctx, row.token); err == nil {
		t.Fatal("accepted early delivery")
	}
	makeDue := func(token string) {
		t.Helper()
		if _, err := r.store.db.Exec("UPDATE agent_schedules SET due_at=? WHERE token=?", ts(time.Now().Add(-72*time.Hour)), token); err != nil {
			t.Fatal(err)
		}
	}
	makeDue(row.token)
	fail = true
	if err := r.svc.DeliverWake(r.ctx, row.token); err == nil {
		t.Fatal("lost occurrence after cloud failure")
	}
	fail = false
	// A failed local transaction after registering the next timer must also
	// leave this occurrence available and discard its unused replacement.
	if _, err := r.store.db.Exec("CREATE TRIGGER reject_schedule BEFORE UPDATE ON agent_schedules BEGIN SELECT RAISE(ABORT,'disk error'); END"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, row.token); err == nil || len(timers) != 2 {
		t.Fatal("failed commit left a replacement timer", err, timers)
	}
	if _, err := r.store.db.Exec("DROP TRIGGER reject_schedule"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.svc.DeliverWake(r.ctx, row.token); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 || turns[1].Status != TurnQueued || turns[1].Trigger != "scheduled" {
		t.Fatalf("expected one queued catch-up: %+v, %v", turns, err)
	}
	items, err := r.store.Items(r.ctx, id, 0, 10)
	var message struct{ Text string }
	if err != nil || len(items) != 2 || json.Unmarshal(items[1].Body, &message) != nil || message.Text != "Scheduled assignment from Outpost:\n\n"+daily.Task {
		t.Fatalf("queued assignment: %+v, %v", items, err)
	}
	next, err := r.store.loadSchedule(r.ctx, scheduleBySession, id)
	if err != nil || next == nil || next.token == row.token || next.Revision != state.Revision || !timers[next.token].After(time.Now()) {
		t.Fatalf("next occurrence: %+v, %v", next, err)
	}
	makeDue(next.token)
	r.svc.CanWake = func(string) bool { return false }
	if err := r.svc.DeliverWake(r.ctx, next.token); err != nil {
		t.Fatal(err)
	}
	cleared, err := r.svc.schedule(r.ctx, id, nil, "")
	if err != nil || cleared.Schedule != nil || len(cleared.Wakes) != 1 || !cleared.Wakes[0].At.Equal(wakeAt) {
		t.Fatalf("revoked schedule: %+v, %v", cleared, err)
	}
	if turns, err = r.store.Turns(r.ctx, id); err != nil || len(turns) != 2 {
		t.Fatal("revocation queued a turn", err)
	}
}

func TestAPausedScheduleKeepsItsDefinitionAndLeavesNoTimer(t *testing.T) {
	r := newRig(t, true)
	const id = "paused-report"
	if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Report", Job: "Report", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	timers := map[string]time.Time{}
	r.svc.ChangeWake = func(_ context.Context, token string, at *time.Time) error {
		if at == nil {
			delete(timers, token)
		} else {
			timers[token] = *at
		}
		return nil
	}
	save := func(def AgentSchedule) ScheduleState {
		t.Helper()
		state, err := r.svc.schedule(r.ctx, id, &scheduleEdit{Schedule: &def}, "delegate")
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	anchor := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	interval := AgentSchedule{Kind: "interval", At: anchor.Format(time.RFC3339Nano), Hours: 6, Task: "check"}
	running := save(interval)
	if running.NextAt == nil || len(timers) != 1 {
		t.Fatalf("running: %+v, timers %v", running, timers)
	}
	old, _ := r.store.loadSchedule(r.ctx, scheduleBySession, id)

	paused := interval
	paused.Paused = true
	state := save(paused)
	if state.NextAt != nil || state.Schedule == nil || !state.Schedule.Paused || state.Schedule.Task != "check" || len(timers) != 0 {
		t.Fatalf("paused: %+v, timers %v", state, timers)
	}
	// It reads back paused, across a restart, and a stray delivery of the old timer runs nothing.
	r.restart()
	r.svc.ChangeWake = func(_ context.Context, token string, at *time.Time) error {
		if at == nil {
			delete(timers, token)
		} else {
			timers[token] = *at
		}
		return nil
	}
	r.svc.CanWake = func(string) bool { return true }
	read, err := r.svc.schedule(r.ctx, id, nil, "")
	if err != nil || read.NextAt != nil || read.Schedule == nil || !read.Schedule.Paused {
		t.Fatalf("read paused: %+v, %v", read, err)
	}
	_ = r.svc.DeliverWake(r.ctx, old.token)
	row, _ := r.store.loadSchedule(r.ctx, scheduleBySession, id)
	_ = r.svc.DeliverWake(r.ctx, row.token)
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 0 {
		t.Fatalf("a paused schedule ran: %+v", turns)
	}

	// Resuming after its first run has passed keeps the interval's phase, from now.
	if _, err := r.store.db.Exec("UPDATE agent_schedules SET definition=json_set(definition,'$.at',?)", anchor.Add(-25*time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	resumed := interval
	resumed.At = anchor.Add(-25 * time.Hour).Format(time.RFC3339Nano)
	state = save(resumed)
	want := anchor.Add(-25 * time.Hour).Add(30 * time.Hour) // the first 6-hour slot after now
	if state.NextAt == nil || !state.NextAt.Equal(want) || len(timers) != 1 {
		t.Fatalf("resumed: next %v, want %v, timers %v", state.NextAt, want, timers)
	}
}
