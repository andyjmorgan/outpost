//go:build unix

package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func namedAgent(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, true)
	_, err := r.svc.SaveAgent(r.ctx, "named", "/work", AgentSettings{Name: "Reviewer", Job: "Review", Harness: "fake"}, "compiled\n\n## Standing prompt\n\ninstructions")
	if err != nil {
		t.Fatal(err)
	}
	r.svc.ChangeWake = func(context.Context, string, *time.Time) error { return nil }
	return r
}
func createNamed(t *testing.T, r *rig, name, policy string) *NamedSchedule {
	t.Helper()
	raw, err := r.svc.mutateSchedule(r.ctx, "create", scheduleMutation{SessionID: "named", RequestID: name, Spec: body(NamedScheduleSpec{AgentSchedule: AgentSchedule{Kind: "daily", Time: "09:00", Zone: "UTC"}, Name: name, WhenDue: policy})}, "")
	if err != nil {
		t.Fatal(err)
	}
	var a NamedSchedule
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	return &a
}
func dueNamed(t *testing.T, r *rig, id string) string {
	t.Helper()
	var token string
	if err := r.store.db.QueryRow("SELECT token FROM named_schedules WHERE id=?", id).Scan(&token); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.db.Exec("UPDATE named_schedules SET due_at=? WHERE id=?", ts(time.Now().Add(-time.Hour)), id); err != nil {
		t.Fatal(err)
	}
	return token
}
func TestNamedMigrationAndIndependentEdits(t *testing.T) {
	r := namedAgent(t)
	old, err := r.svc.schedule(r.ctx, "named", &scheduleEdit{Schedule: &AgentSchedule{Kind: "daily", Time: "03:57", Zone: "UTC", Task: "production", CompactAfter: true}}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	original, _ := r.store.loadSchedule(r.ctx, scheduleBySession, "named")
	wake, err := r.svc.AddWake(r.ctx, "named", time.Now().Add(time.Hour), "independent", "")
	if err != nil {
		t.Fatal(err)
	}
	second := createNamed(t, r, "Review", "skip")
	list, err := r.store.namedSchedules(r.ctx, "named")
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%+v %v", list, err)
	}
	var first *NamedSchedule
	for _, a := range list {
		if a.ID != second.ID {
			first = a
		}
	}
	if first.token != original.token || !first.NextAt.Equal(*old.NextAt) || first.caller != "owner" || first.Spec.Task != "production" || !first.Spec.CompactAfter {
		t.Fatalf("migration changed definition: %+v", first)
	}
	if _, err = r.svc.schedule(r.ctx, "named", nil, ""); err == nil {
		t.Fatal("legacy read concealed multiple schedules")
	}
	req := scheduleMutation{SessionID: "named", ID: second.ID, Revision: second.Revision, RequestID: "rename", Patch: body(map[string]any{"name": "Weekly review"})}
	raw, err := r.svc.mutateSchedule(r.ctx, "update", req, "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.svc.mutateSchedule(r.ctx, "update", req, "")
	if err != nil || string(raw) != string(again) {
		t.Fatal("retry changed response", err)
	}
	req.RequestID = "stale"
	if _, err := r.svc.mutateSchedule(r.ctx, "update", req, ""); err == nil {
		t.Fatal("accepted stale edit")
	}
	req.ID, req.Revision, req.RequestID = first.ID, first.Revision, "first"
	if _, err := r.svc.mutateSchedule(r.ctx, "update", req, ""); err == nil {
		t.Fatal("accepted duplicate name")
	}
	req.Patch = body(map[string]any{"task": "revised"})
	if _, err := r.svc.mutateSchedule(r.ctx, "update", req, ""); err != nil {
		t.Fatal("unrelated definition conflict", err)
	}
	wakes, _ := r.store.wakes(r.ctx, "named")
	if len(wakes) != 1 || wakes[0].ID != wake.ID {
		t.Fatal("schedule edit changed wakes")
	}
	var version int
	r.store.db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 2 {
		t.Fatal("missing schema marker")
	}
}
func TestNamedWaitSkipBoundedQueueAndReplay(t *testing.T) {
	r := namedAgent(t)
	wait := createNamed(t, r, "Wait", "wait")
	skip := createNamed(t, r, "Skip", "skip")
	r.must(r.cmd("named", "turn.send", map[string]string{"text": "busy"}))
	r.untilCalls(1)
	token := dueNamed(t, r, wait.ID)
	for range 2 {
		if err := r.svc.DeliverWake(r.ctx, token); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, skip.ID)); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, wait.ID)); err != nil {
		t.Fatal(err)
	}
	queued, _ := r.store.TurnsWithStatus(r.ctx, "named", TurnQueued)
	if len(queued) != 1 {
		t.Fatalf("queued=%d", len(queued))
	}
	var runs, skipped int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_runs").Scan(&runs)
	r.store.db.QueryRow("SELECT count(*) FROM schedule_runs WHERE status='skipped'").Scan(&skipped)
	if runs != 3 || skipped != 2 {
		t.Fatalf("runs=%d skipped=%d", runs, skipped)
	}
	_, err := r.svc.mutateSchedule(r.ctx, "update", scheduleMutation{SessionID: "named", ID: wait.ID, Revision: wait.Revision, RequestID: "pause", Patch: body(map[string]any{"paused": true})}, "")
	if err != nil {
		t.Fatal(err)
	}
	queued, _ = r.store.TurnsWithStatus(r.ctx, "named", TurnQueued)
	if len(queued) != 0 {
		t.Fatal("pause did not cancel queued run")
	}
}
func TestNamedOfflineCommitAndUnsupportedPolicy(t *testing.T) {
	r := namedAgent(t)
	r.svc.ChangeWake = func(context.Context, string, *time.Time) error { return errors.New("offline") }
	a := createNamed(t, r, "Offline", "wait")
	var count int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_timer_outbox").Scan(&count)
	if count != 1 {
		t.Fatal("lost timer outbox")
	}
	r.svc.flushScheduleTimers(r.ctx)
	r.store.db.QueryRow("SELECT count(*) FROM schedule_timer_outbox").Scan(&count)
	if count != 1 {
		t.Fatal("cleared failed timer")
	}
	for _, patch := range []any{map[string]any{"whenDue": "check"}, map[string]any{"unknownSafety": true}, map[string]any{"paused": nil}} {
		_, err := r.svc.mutateSchedule(r.ctx, "update", scheduleMutation{SessionID: "named", ID: a.ID, Revision: a.Revision, RequestID: "bad", Patch: body(patch)}, "")
		if err == nil {
			t.Fatal("accepted unsupported policy", patch)
		}
	}
	r.svc.ScheduleMigrationSafe = func() error { return errors.New("old fallback") }
	_, err := r.svc.SaveAgent(r.ctx, "other", "/work", AgentSettings{Name: "Other", Harness: "fake"}, "compiled\n\n## Standing prompt\n\ninstructions")
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.svc.mutateSchedule(r.ctx, "create", scheduleMutation{SessionID: "other", RequestID: "unsafe", Spec: body(a.Spec)}, "")
	if err == nil {
		t.Fatal("migration ignored unsafe rollback")
	}
}
func TestWeeklyScheduleSkipsNonexistentSunday(t *testing.T) {
	now, _ := time.Parse(time.RFC3339, "2026-03-22T02:00:00Z")
	spec := NamedScheduleSpec{AgentSchedule: AgentSchedule{Kind: "weekly", Time: "01:30", Zone: "Europe/Dublin"}, Name: "Weekly", WhenDue: "skip", Day: 0}
	next, err := nextNamed(&spec, now, nil)
	if err != nil || ts(next) != "2026-04-05T00:30:00Z" {
		t.Fatalf("%s %v", ts(next), err)
	}
}

func TestNamedArchiveHoldsEveryTimerUntilRestore(t *testing.T) {
	a := namedAgent(t)
	first := createNamed(t, a, "Production", "wait")
	second := createNamed(t, a, "Review", "skip")
	_, err := a.svc.mutateSchedule(a.ctx, "update", scheduleMutation{SessionID: "named", ID: second.ID, Revision: second.Revision, RequestID: "paused", Patch: body(map[string]any{"paused": true})}, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := a.svc.BackupAgent(a.ctx, "named", "")
	if err != nil {
		t.Fatal(err)
	}
	var ar AgentArchive
	if err := json.Unmarshal(raw, &ar); err != nil {
		t.Fatal(err)
	}
	if ar.Version != 2 || len(ar.Timers.Schedules) != 2 {
		t.Fatalf("archive: %s", raw)
	}
	b := newRig(t, true)
	b.svc.ChangeWake = func(context.Context, string, *time.Time) error { return nil }
	restored, err := b.svc.RestoreAgent(b.ctx, &ar, "/work", "compiled\n\n## Standing prompt\n\ninstructions", "restored")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := b.store.namedSchedules(b.ctx, "named")
	if len(list) != 0 || !restored.Agent.PendingTimers {
		t.Fatal("imported timers activated")
	}
	var version int
	b.store.db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 2 {
		t.Fatal("held timers lost their schema guard")
	}
	preview, err := b.svc.PendingAgentTimers(b.ctx, "named")
	if err != nil || len(preview.(agentTimers).Schedules) != 2 {
		t.Fatalf("incomplete preview: %v %v", preview, err)
	}
	if err := b.svc.ApplyAgentTimers(b.ctx, "named", "restored", false, "restorer"); err != nil {
		t.Fatal(err)
	}
	list, _ = b.store.namedSchedules(b.ctx, "named")
	if len(list) != 2 {
		t.Fatal("lost schedules")
	}
	for _, row := range list {
		if row.caller != "restorer" {
			t.Fatal("restored schedule lost authorizing principal")
		}
		if row.ID == first.ID && row.NextAt == nil {
			t.Fatal("enabled timer not restored")
		}
		if row.ID == second.ID && (!row.Spec.Paused || row.NextAt != nil) {
			t.Fatal("paused timer rearmed")
		}
	}
}

func TestNamedPauseRollsBackOnStorageFailure(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Atomic", "wait")
	token := dueNamed(t, r, a.ID)
	if _, err := r.store.db.Exec("CREATE TRIGGER reject_run BEFORE INSERT ON schedule_runs BEGIN SELECT RAISE(ABORT,'disk error'); END"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, token); err == nil {
		t.Fatal("admitted without durable history")
	}
	var stored string
	r.store.db.QueryRow("SELECT token FROM named_schedules WHERE id=?", a.ID).Scan(&stored)
	if stored != token {
		t.Fatal("lost uncommitted occurrence")
	}
	r.store.db.Exec("DROP TRIGGER reject_run")
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	r.untilCalls(1)
	r.restart()
	r.svc.ChangeWake = func(context.Context, string, *time.Time) error { return nil }
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	var count int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_runs").Scan(&count)
	if count != 1 {
		t.Fatal("restart replay duplicated run")
	}
}

// An agent with the single schedule from before named schedules is shown it as one schedule,
// unchanged, and nothing is rewritten until someone edits it. The first edit carries the whole
// definition, its next run, its token and who set it into the named store; the legacy wakes
// stay as they were.
func TestLegacyScheduleCarriesOverUnchanged(t *testing.T) {
	r := namedAgent(t)
	old, err := r.svc.schedule(r.ctx, "named", &scheduleEdit{Schedule: &AgentSchedule{Kind: "daily", Time: "06:30", Zone: "Europe/London", Task: "morning brief", CompactAfter: true}}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	original, _ := r.store.loadSchedule(r.ctx, scheduleBySession, "named")
	wake, err := r.svc.AddWake(r.ctx, "named", time.Now().Add(time.Hour), "kept", "")
	if err != nil {
		t.Fatal(err)
	}
	// Read: one schedule, as it was, and nothing migrated.
	list, err := r.store.namedSchedules(r.ctx, "named")
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v %v", list, err)
	}
	shown := list[0]
	if shown.Spec.Name != "Schedule" || shown.Spec.WhenDue != "wait" || shown.Spec.Kind != "daily" || shown.Spec.Time != "06:30" || shown.Spec.Zone != "Europe/London" ||
		shown.Spec.Task != "morning brief" || !shown.Spec.CompactAfter || !shown.NextAt.Equal(*old.NextAt) || shown.token != original.token {
		t.Fatalf("legacy schedule shown changed: %+v", shown)
	}
	if migrated, err := r.store.usesNamedSchedules(r.ctx, "named"); err != nil || migrated {
		t.Fatalf("reading migrated the schedule: %v %v", migrated, err)
	}
	if again, err := r.svc.schedule(r.ctx, "named", nil, ""); err != nil || again.Schedule == nil || again.Schedule.Task != "morning brief" {
		t.Fatalf("legacy read after listing: %+v %v", again, err)
	}
	// The first edit, with no switch to allow it, migrates and keeps everything it did not change.
	req := scheduleMutation{SessionID: "named", ID: shown.ID, Revision: shown.Revision, RequestID: "rename", Patch: body(map[string]any{"name": "Morning"})}
	if _, err := r.svc.mutateSchedule(r.ctx, "update", req, ""); err != nil {
		t.Fatal(err)
	}
	if migrated, err := r.store.usesNamedSchedules(r.ctx, "named"); err != nil || !migrated {
		t.Fatalf("edit did not migrate: %v %v", migrated, err)
	}
	list, err = r.store.namedSchedules(r.ctx, "named")
	if err != nil || len(list) != 1 {
		t.Fatalf("after edit list=%+v %v", list, err)
	}
	got := list[0]
	if got.ID != shown.ID || got.Spec.Name != "Morning" || got.Spec.Task != "morning brief" || !got.Spec.CompactAfter || got.Spec.Zone != "Europe/London" ||
		!got.NextAt.Equal(*old.NextAt) || got.token != original.token || got.caller != "owner" {
		t.Fatalf("migration changed the schedule: %+v", got)
	}
	if wakes, _ := r.store.wakes(r.ctx, "named"); len(wakes) != 1 || wakes[0].ID != wake.ID {
		t.Fatal("migration changed wakes")
	}
}

func TestNamedRetryReturnsTheSameReceipt(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Retry", "wait")
	req := scheduleMutation{SessionID: "named", ID: a.ID, Revision: a.Revision, RequestID: "rename", Patch: body(map[string]any{"name": "Renamed"})}
	first, err := r.svc.mutateSchedule(r.ctx, "update", req, "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.svc.mutateSchedule(r.ctx, "update", req, "")
	if err != nil || string(first) != string(again) {
		t.Fatalf("lost receipt: %s %v", again, err)
	}
}

func TestNamedAuthorityUnavailableAndRevoked(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Authority", "wait")
	if _, err := r.store.db.Exec("UPDATE named_schedules SET caller='owner' WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	allowed, known := false, false
	r.svc.ScheduleAuthority = func(string) (bool, bool) { return allowed, known }
	token := dueNamed(t, r, a.ID)
	if err := r.svc.DeliverWake(r.ctx, token); err == nil {
		t.Fatal("admitted with unknown authority")
	}
	var n int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_runs").Scan(&n)
	if n != 0 {
		t.Fatal("consumed occurrence while authority unknown")
	}
	allowed, known = true, true
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	rt := r.untilCalls(1)
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, a.ID)); err != nil {
		t.Fatal(err)
	}
	allowed = false
	if err := r.svc.reconcileScheduleAuthority(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.untilCalls(2)
	if got := rt.Calls(); got[len(got)-1] != "interrupt" {
		t.Fatal("active schedule not stopped", got)
	}
	queued, _ := r.store.TurnsWithStatus(r.ctx, "named", TurnQueued)
	if len(queued) != 0 {
		t.Fatal("revoked queue not cancelled")
	}
	if err := r.svc.reconcileScheduleAuthority(r.ctx); err != nil {
		t.Fatal(err)
	}
	if len(rt.Calls()) != 2 {
		t.Fatal("duplicate interrupt")
	}
}

func TestNamedWaitKeepsParkedQuestionAndHumanPriority(t *testing.T) {
	for _, resolve := range []string{"answer", "dismiss"} {
		t.Run(resolve, func(t *testing.T) {
			r := namedAgent(t)
			a := createNamed(t, r, "Review", "wait")
			r.must(r.cmd("named", "turn.send", map[string]string{"text": "work"}))
			rt := r.untilCalls(1)
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "q", Kind: "question", Title: "Clarify", Answer: AnswerMessage, Questions: []Question{{ID: "q1", Text: "Which version?"}}}}
			r.until("named", "question", func(s *Session) bool { return s.PendingRequest != nil })
			if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, a.ID)); err != nil {
				t.Fatal(err)
			}
			rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
			r.until("named", "parked", func(s *Session) bool { return s.Status == StatusWaiting && s.ActiveTurnID == nil })
			if len(rt.Calls()) != 1 {
				t.Fatal("schedule answered a human question")
			}
			if resolve == "answer" {
				r.must(r.cmd("named", "turn.send", map[string]string{"text": "use version two"}))
				r.untilCalls(2)
				if rt.Calls()[1] != "start:use version two" {
					t.Fatalf("schedule ran before answer: %v", rt.Calls())
				}
				rt.events <- AdapterEvent{Kind: EventTurnStarted}
				rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
				r.untilCalls(3)
			} else {
				r.must(r.cmd("named", "turn.interrupt", nil))
				r.untilCalls(2)
			}
			calls := rt.Calls()
			if !strings.Contains(calls[len(calls)-1], "Scheduled assignment from Outpost: Review") {
				t.Fatal("schedule stranded", calls)
			}
		})
	}
}

func TestNamedRevisionCheckedInsideTransaction(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Before", "wait")
	original, _ := r.store.namedSchedules(r.ctx, "named")
	_, err := r.svc.mutateSchedule(r.ctx, "update", scheduleMutation{SessionID: "named", ID: a.ID, Revision: a.Revision, RequestID: "cosmetic", Patch: body(map[string]any{"name": "After"})}, "")
	if err != nil {
		t.Fatal(err)
	}
	stale := *original[0]
	stale.Spec.Name = "Stale"
	_, err = r.svc.commit(r.ctx, Write{namedSchedule: &namedScheduleWrite{session: "named", previous: stale.token, expectedRevision: a.Revision, next: &stale}})
	if err == nil {
		t.Fatal("stale transaction overwrote cosmetic edit with unchanged token")
	}
	list, _ := r.store.namedSchedules(r.ctx, "named")
	if list[0].Spec.Name != "After" {
		t.Fatal("failed transaction changed definition")
	}
	var audits int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_audit").Scan(&audits)
	if audits != 2 {
		t.Fatalf("audit count %d", audits)
	}
}

func TestNamedWaitStartsWhenBackgroundWorkEnds(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Review", "wait")
	r.must(r.cmd("named", "turn.send", map[string]string{"text": "work"}))
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "bg", Kind: "command", Title: "Background", Status: TaskRunning}}}
	r.until("named", "background", func(s *Session) bool { return len(s.BackgroundTasks) == 1 })
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until("named", "idle", func(s *Session) bool { return s.ActiveTurnID == nil })
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, a.ID)); err != nil {
		t.Fatal(err)
	}
	if len(rt.Calls()) != 1 {
		t.Fatal("ran during background work")
	}
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "bg", Status: TaskCompleted}}
	r.untilCalls(2)
	if !strings.Contains(rt.Calls()[1], "Scheduled assignment") {
		t.Fatal("schedule stranded", rt.Calls())
	}
}

func TestNamedUnavailableGrantDoesNotStarveOtherSchedules(t *testing.T) {
	r := namedAgent(t)
	blocked := createNamed(t, r, "Blocked", "wait")
	ready := createNamed(t, r, "Ready", "wait")
	dueNamed(t, r, blocked.ID)
	token := dueNamed(t, r, ready.ID)
	r.store.db.Exec("UPDATE named_schedules SET caller='offline' WHERE id=?", blocked.ID)
	r.svc.ScheduleAuthority = func(string) (bool, bool) { return false, false }
	_ = r.svc.DeliverWake(r.ctx, token)
	rt := r.untilCalls(1)
	if !strings.Contains(rt.Calls()[0], "Scheduled assignment from Outpost: Ready") {
		t.Fatal(rt.Calls())
	}
}

func TestNamedCrashOutcomeUnknownHoldsQueueForHumanReview(t *testing.T) {
	r := namedAgent(t)
	a := createNamed(t, r, "Review", "wait")
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, a.ID)); err != nil {
		t.Fatal(err)
	}
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until("named", "running", func(s *Session) bool { return s.Status == StatusRunning })
	if err := r.svc.DeliverWake(r.ctx, dueNamed(t, r, a.ID)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r.restart()
		sess, _ := r.store.Session(r.ctx, "named")
		if sess.Status != StatusFailed || sess.LastError == nil || sess.LastError.Class != "outcome_unknown" {
			t.Fatalf("lost uncertainty: %+v", sess)
		}
		if r.fake.last() != nil {
			t.Fatal("automatically continued interrupted scheduled work")
		}
	}
	var count int
	r.store.db.QueryRow("SELECT count(*) FROM schedule_runs WHERE status='outcome_unknown'").Scan(&count)
	if count != 1 {
		t.Fatal("history concealed unknown outcome")
	}
	r.must(r.cmd("named", "turn.send", map[string]string{"text": "I reviewed the results"}))
	rt = r.untilCalls(1)
	if rt.Calls()[0] != "start:I reviewed the results" {
		t.Fatal("queued schedule bypassed review", rt.Calls())
	}
}
