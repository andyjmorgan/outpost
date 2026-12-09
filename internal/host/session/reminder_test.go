//go:build unix

package session

import (
	"context"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func (r *rig) reminderToken(id string) string {
	r.t.Helper()
	token, err := r.store.reminderToken(r.ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return token
}

func (r *rig) sessionNow(id string) *Session {
	r.t.Helper()
	sess, err := r.store.Session(r.ctx, id)
	if err != nil || sess == nil {
		r.t.Fatal(sess, err)
	}
	return sess
}

func TestAReminderNotifiesTheOwnerWithoutWakingTheAgent(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	var sent []wire.HostNotifyOperatorParams
	r.svc.Notify = func(_ context.Context, p wire.HostNotifyOperatorParams) error {
		sent = append(sent, p)
		return nil
	}
	id := r.start("hello")
	r.must(r.cmd(id, "session.rename", map[string]string{"title": "Ship the\nrelease"}))
	before := r.sessionNow(id)
	texts := len(r.texts(id))

	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	r.must(r.cmd(id, "session.remind", map[string]any{"at": at}))
	sess := r.sessionNow(id)
	if sess.Reminder == nil || !sess.Reminder.At.Equal(at) || sess.Reminder.FiredAt != nil {
		t.Fatalf("reminder = %+v", sess.Reminder)
	}
	if !sess.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("setting a reminder must not count as the agent's activity")
	}
	token := r.reminderToken(id)
	if !tm[token].Equal(at) || len(tm) != 1 {
		t.Fatalf("timers = %v", tm)
	}
	if err := r.svc.DeliverWake(r.ctx, token); err == nil {
		t.Fatal("a reminder went off early")
	}

	if _, err := r.store.db.Exec("UPDATE session_reminders SET due_at=? WHERE token=?", ts(time.Now().Add(-time.Minute)), token); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	sess = r.sessionNow(id)
	if sess.Reminder == nil || sess.Reminder.FiredAt == nil {
		t.Fatalf("reminder after going off = %+v", sess.Reminder)
	}
	// No words, and so no title, leave the machine for the relay.
	if len(sent) != 1 || *sent[0].SessionID != id || sent[0].Message != nil || *sent[0].Reason != wire.NoticeReasonReminder || *sent[0].Kind != wire.NoticeKindSteer || sent[0].RequestID != nil {
		t.Fatalf("notifications = %+v", sent)
	}
	if after := r.sessionNow(id); len(r.texts(id)) != texts || after.Status != before.Status || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("a reminder must not give the agent a turn")
	}
	// A replay of the same timer does nothing more.
	if err := r.svc.DeliverWake(r.ctx, token); err != nil || len(sent) != 1 {
		t.Fatal(err, len(sent))
	}
	// Opening the session clears it.
	r.must(r.cmd(id, "session.remind", map[string]any{}))
	if r.sessionNow(id).Reminder != nil || r.reminderToken(id) != "" {
		t.Fatal("reminder not cleared")
	}
}

func TestMovingOrClearingAReminderWithdrawsItsTimer(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	id := r.start("hello")
	r.must(r.cmd(id, "session.remind", map[string]any{"at": time.Now().Add(time.Hour)}))
	first := r.reminderToken(id)
	later := time.Now().Add(24 * time.Hour).UTC()
	r.must(r.cmd(id, "session.remind", map[string]any{"at": later}))
	second := r.reminderToken(id)
	if second == first || len(tm) != 1 || !tm[second].Equal(later) {
		t.Fatalf("timers after moving = %v", tm)
	}
	r.must(r.cmd(id, "session.remind", nil))
	if len(tm) != 0 || r.sessionNow(id).Reminder != nil {
		t.Fatalf("timers after clearing = %v", tm)
	}
	if _, err := r.cmd(id, "session.remind", map[string]any{"at": time.Now().Add(-time.Minute)}); code(err) != "invalid" {
		t.Fatalf("a past reminder: %v", err)
	}
	if len(tm) != 0 {
		t.Fatalf("a refused reminder left a timer: %v", tm)
	}
}

func TestDeletingASessionWithdrawsItsReminder(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	id := r.start("hello")
	r.must(r.cmd(id, "session.remind", map[string]any{"at": time.Now().Add(time.Hour)}))
	r.must(r.cmd(id, "session.delete", nil))
	if len(tm) != 0 {
		t.Fatalf("timers = %v", tm)
	}
	var n int
	if err := r.store.db.QueryRow("SELECT COUNT(*) FROM session_reminders").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestDeletingANamedAgentWithdrawsItsReminder(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	const id = "navi"
	newAgent(t, r, id)
	r.must(r.cmd(id, "session.remind", map[string]any{"at": time.Now().Add(time.Hour)}))
	if len(tm) != 1 {
		t.Fatalf("timers = %v", tm)
	}
	if err := r.svc.DeleteAgent(r.ctx, id, "", func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if len(tm) != 0 {
		t.Fatalf("timers = %v", tm)
	}
}

func TestAReminderForAMissingSessionIsRefusedWithoutATimer(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	if _, err := r.cmd("ses_nope", "session.remind", map[string]any{"at": time.Now().Add(time.Hour)}); code(err) != "not_found" {
		t.Fatal(err)
	}
	if len(tm) != 0 {
		t.Fatalf("timers = %v", tm)
	}
}
