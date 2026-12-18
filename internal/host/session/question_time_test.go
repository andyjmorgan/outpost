//go:build unix

package session

import (
	"context"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// timeRig is an answerRig with cloud timers and the alerts it sent.
func timeRig(t *testing.T) (*rig, timers, *[]QuestionAlert) {
	t.Helper()
	r := answerRig(t)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	alerts := &[]QuestionAlert{}
	r.svc.NotifyQuestion = func(_ context.Context, a QuestionAlert) error {
		*alerts = append(*alerts, a)
		return nil
	}
	return r, tm, alerts
}

// due moves a question's times into the past, as if they had come.
func (r *rig) due(id string) {
	r.t.Helper()
	past := ts(time.Now().Add(-time.Minute))
	if _, err := r.store.db.Exec(`UPDATE inbox_questions SET snoozed_until=CASE WHEN snoozed_until IS NULL THEN NULL ELSE ? END,
	  ask_again_at=CASE WHEN ask_again_at IS NULL THEN NULL ELSE ? END WHERE id=?`, past, past, id); err != nil {
		r.t.Fatal(err)
	}
}

func hour(n int) time.Time {
	return time.Now().Add(time.Duration(n) * time.Hour).UTC().Truncate(time.Second)
}

func TestASnoozedQuestionComesBackWithOneAlert(t *testing.T) {
	r, tm, alerts := timeRig(t)
	id := r.asks(fullAsk()).ID
	if len(*alerts) != 1 || len(tm) != 0 {
		t.Fatalf("after asking: %d alerts, timers %v", len(*alerts), tm)
	}
	sub := r.svc.inbox.subscribe()
	defer r.svc.inbox.unsubscribe(sub)

	until := hour(3)
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id, "until": until}))
	q := r.kept(id)
	if q.State != QuestionSnoozed || q.SnoozedUntil == nil || !q.SnoozedUntil.Equal(until) || q.timer == "" || !tm[q.timer].Equal(until) || len(tm) != 1 {
		t.Fatalf("snoozed = %+v, timers %v", q, tm)
	}
	if e := <-sub.C; e.Type != wire.InboxEventTypeQuestionUpdated || e.Question == nil || e.Question.State != QuestionSnoozed {
		t.Fatalf("event = %+v", e)
	}
	card := q.wireCard()
	if card.State != wire.QuestionStateSnoozed || card.SnoozedUntil == nil || *card.SnoozedUntil != wire.Time(until) {
		t.Fatalf("card = %+v", card)
	}
	// The agent is not told: nothing was decided.
	if texts := r.texts("navi"); len(texts) != 0 {
		t.Fatalf("the agent was given %q", texts)
	}
	// Early, the timer does nothing.
	if err := r.svc.DeliverWake(r.ctx, q.timer); err == nil {
		t.Fatal("a snooze ended early")
	}
	if r.kept(id).State != QuestionSnoozed || len(*alerts) != 1 {
		t.Fatal("an early timer changed the question")
	}

	r.due(id)
	token := q.timer
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	q = r.kept(id)
	if q.State != QuestionOpen || q.SnoozedUntil != nil || q.timer != "" {
		t.Fatalf("after the snooze = %+v", q)
	}
	if len(*alerts) != 2 || (*alerts)[1].QuestionID != id || (*alerts)[1].Title != q.Title {
		t.Fatalf("alerts = %+v", *alerts)
	}
	// A replay of the same timer alerts nobody again.
	_ = r.svc.DeliverWake(r.ctx, token)
	if len(*alerts) != 2 {
		t.Fatalf("a replayed timer alerted again: %d", len(*alerts))
	}
	want := []string{"filed", "alerted", "snoozed", "resumed", "alerted"}
	if got := r.steps(id); len(got) != len(want) {
		t.Fatalf("steps = %v", got)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("steps = %v, want %v", got, want)
			}
		}
	}
	events, _ := r.store.QuestionEvents(r.ctx, id)
	if events[2].ActorKind != "user" || events[2].ActorName != "Chrome on studio-mac" || events[3].ActorKind != "host" {
		t.Fatalf("who = %+v, %+v", events[2], events[3])
	}
	// It can still be answered as any open question.
	r.ok(r.question("question.answer", person, map[string]any{"questionId": id, "revision": q.Revision, "option": "switch"}))
}

func TestLiftingASnoozeBringsTheQuestionBackQuietly(t *testing.T) {
	r, tm, alerts := timeRig(t)
	id := r.asks(fullAsk()).ID
	if err := r.question("question.snooze", person, map[string]any{"questionId": id}); err == nil {
		t.Fatal("a question that is not snoozed was brought back")
	}
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id, "until": hour(2)}))
	first := r.kept(id).timer
	// Snoozed again to another time: one timer, the new one.
	r.ok(r.question("question.snooze", delegate, map[string]any{"questionId": id, "until": hour(5)}))
	q := r.kept(id)
	if q.timer == first || len(tm) != 1 || !tm[q.timer].Equal(*q.SnoozedUntil) {
		t.Fatalf("moved snooze = %+v, timers %v", q, tm)
	}
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id}))
	q = r.kept(id)
	if q.State != QuestionOpen || q.SnoozedUntil != nil || q.timer != "" || len(tm) != 0 {
		t.Fatalf("lifted = %+v, timers %v", q, tm)
	}
	if len(*alerts) != 1 {
		t.Fatalf("lifting a snooze alerted: %d", len(*alerts))
	}
	events, _ := r.store.QuestionEvents(r.ctx, id)
	if last := events[len(events)-1]; last.Type != "resumed" || last.ActorKind != "user" {
		t.Fatalf("last step = %+v", last)
	}
	if by := events[len(events)-2]; by.Type != "snoozed" || by.ActorKind != "delegate" {
		t.Fatalf("the delegate's snooze = %+v", by)
	}
}

func TestOnlyThePersonSnoozesAndOnlyAWaitingQuestion(t *testing.T) {
	r, tm, _ := timeRig(t)
	id := r.asks(fullAsk()).ID
	agent := Allowed{FullAccess: true, Paths: true, Delegate: "outpost-local", Agent: true}
	if err := r.question("question.snooze", agent, map[string]any{"questionId": id, "until": hour(1)}); code(err) != "forbidden" {
		t.Fatalf("an agent's snooze = %v", err)
	}
	if err := r.question("question.snooze", person, map[string]any{"questionId": id, "until": time.Now().Add(-time.Minute)}); code(err) != "invalid" {
		t.Fatalf("a snooze into the past = %v", err)
	}
	if err := r.question("question.snooze", person, map[string]any{"questionId": "qst_nope", "until": hour(1)}); code(err) != "not_found" {
		t.Fatalf("an unknown question = %v", err)
	}
	r.ok(r.question("question.drop", person, map[string]any{"questionId": id}))
	if err := r.question("question.snooze", person, map[string]any{"questionId": id, "until": hour(1)}); reason(err) != "closed" {
		t.Fatalf("snoozing a closed question = %v", err)
	}
	if len(tm) != 0 {
		t.Fatalf("a refused snooze left a timer: %v", tm)
	}
	// Without a scheduler there is nothing to bring it back.
	r.svc.ChangeWake = nil
	other := r.asks(ask("other", "Another?")).ID
	if err := r.question("question.snooze", person, map[string]any{"questionId": other, "until": hour(1)}); code(err) != "unavailable" {
		t.Fatalf("a snooze with no scheduler = %v", err)
	}
}

func TestAskAgainAfterAlertsOnceMore(t *testing.T) {
	r, tm, alerts := timeRig(t)
	at := hour(48)
	p := fullAsk()
	p.AskAgainAfter = wire.Ptr(wire.Time(at))
	id := r.asks(p).ID
	q := r.kept(id)
	if q.AskAgainAt == nil || !q.AskAgainAt.Equal(at) || q.timer == "" || !tm[q.timer].Equal(at) || len(tm) != 1 {
		t.Fatalf("asked = %+v, timers %v", q, tm)
	}
	if card := q.wireCard(); card.AskAgainAt == nil || *card.AskAgainAt != wire.Time(at) {
		t.Fatalf("card = %+v", card)
	}
	// Asked again under the key without a time, the time stays; with the same time, the timer does.
	r.asks(fullAsk())
	r.asks(p)
	if again := r.kept(id); again.timer != q.timer || len(tm) != 1 {
		t.Fatalf("after asking again: timer %q (was %q), timers %v", again.timer, q.timer, tm)
	}
	// A new time moves the timer.
	later := hour(72)
	p.AskAgainAfter = wire.Ptr(wire.Time(later))
	r.asks(p)
	moved := r.kept(id)
	if moved.timer == q.timer || !tm[moved.timer].Equal(later) || len(tm) != 1 {
		t.Fatalf("moved = %+v, timers %v", moved, tm)
	}

	r.due(id)
	if err := r.svc.DeliverWake(r.ctx, moved.timer); err != nil {
		t.Fatal(err)
	}
	q = r.kept(id)
	if q.State != QuestionOpen || q.AskAgainAt != nil || q.timer != "" {
		t.Fatalf("after asking again = %+v", q)
	}
	if len(*alerts) != 2 {
		t.Fatalf("alerts = %d", len(*alerts))
	}
	_ = r.svc.DeliverWake(r.ctx, moved.timer)
	if len(*alerts) != 2 {
		t.Fatal("it asked again twice")
	}
	bad := fullAsk()
	bad.Key = "past"
	bad.AskAgainAfter = wire.Ptr(wire.Time(time.Now().Add(-time.Hour)))
	if _, err := r.svc.AskQuestion(r.ctx, from("navi"), bad); code(err) != "invalid" {
		t.Fatalf("a time to ask again in the past = %v", err)
	}
}

func TestASnoozeHoldsTheTimeToAskAgain(t *testing.T) {
	r, tm, alerts := timeRig(t)
	p := fullAsk()
	p.AskAgainAfter = wire.Ptr(wire.Time(hour(48)))
	id := r.asks(p).ID
	asked := r.kept(id).timer

	// Snoozed past nothing: when it ends, the time to ask again is still ahead and gets a timer.
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id, "until": hour(1)}))
	snoozed := r.kept(id)
	if _, still := tm[asked]; still || len(tm) != 1 || snoozed.AskAgainAt == nil {
		t.Fatalf("snoozed = %+v, timers %v", snoozed, tm)
	}
	if _, err := r.store.db.Exec(`UPDATE inbox_questions SET snoozed_until=? WHERE id=?`, ts(time.Now().Add(-time.Minute)), id); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, snoozed.timer); err != nil {
		t.Fatal(err)
	}
	back := r.kept(id)
	if back.State != QuestionOpen || back.AskAgainAt == nil || back.timer == "" || back.timer == snoozed.timer || !tm[back.timer].Equal(*back.AskAgainAt) {
		t.Fatalf("back = %+v, timers %v", back, tm)
	}
	if len(*alerts) != 2 {
		t.Fatalf("alerts = %d", len(*alerts))
	}

	// Snoozed past its time to ask again: coming back is the one alert.
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id, "until": hour(1)}))
	token := r.kept(id).timer
	r.due(id)
	if err := r.svc.DeliverWake(r.ctx, token); err != nil {
		t.Fatal(err)
	}
	q := r.kept(id)
	// The timers that went off are the cloud's to forget; the machine holds none.
	pending, err := r.svc.PendingTimers(r.ctx)
	if q.State != QuestionOpen || q.AskAgainAt != nil || q.timer != "" || err != nil || len(pending) != 0 {
		t.Fatalf("after both passed = %+v, holding %v, %v", q, pending, err)
	}
	if len(*alerts) != 3 {
		t.Fatalf("alerts = %d, want one for coming back", len(*alerts))
	}
}

func TestClosingAQuestionWithdrawsItsTimer(t *testing.T) {
	r, tm, alerts := timeRig(t)
	p := fullAsk()
	p.AskAgainAfter = wire.Ptr(wire.Time(hour(48)))
	id := r.asks(p).ID
	r.ok(r.question("question.answer", person, map[string]any{"questionId": id, "revision": int64(1), "option": "switch"}))
	if len(tm) != 0 {
		t.Fatalf("an answered question kept its timer: %v", tm)
	}

	p.Key = "second"
	second := r.asks(p).ID
	token := r.kept(second).timer
	if _, err := r.svc.WithdrawQuestion(r.ctx, from("navi"), &wire.QuestionsWithdrawParams{ID: &second}); err != nil {
		t.Fatal(err)
	}
	if len(tm) != 0 {
		t.Fatalf("a withdrawn question kept its timer: %v", tm)
	}
	// One that still fires finds nothing and alerts nobody.
	before := len(*alerts)
	_ = r.svc.DeliverWake(r.ctx, token)
	if len(*alerts) != before {
		t.Fatal("a closed question alerted")
	}

	// New options under the key are another question, and it keeps the time.
	p.Key = "third"
	third := r.asks(p).ID
	held := r.kept(third).timer
	replaced := ask("third", "Now with other options?")
	replaced.Options = []wire.QuestionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}
	replaced.Recommended = nil
	next := r.asks(replaced).ID
	if next == third {
		t.Fatal("other options did not open another question")
	}
	if q := r.kept(next); q.timer != held || q.AskAgainAt == nil || len(tm) != 1 {
		t.Fatalf("the replacement = %+v, timers %v", q, tm)
	}
	// Every timer the machine reports is one a waiting question holds.
	pending, err := r.svc.PendingTimers(r.ctx)
	if err != nil || len(pending) != 1 || pending[held].IsZero() {
		t.Fatalf("pending timers = %v, %v", pending, err)
	}
}

func TestARestoredQuestionCarriesNoTimer(t *testing.T) {
	r, _, _ := timeRig(t)
	p := fullAsk()
	p.AskAgainAfter = wire.Ptr(wire.Time(hour(48)))
	id := r.asks(p).ID
	r.ok(r.question("question.snooze", person, map[string]any{"questionId": id, "until": hour(1)}))
	archived, err := r.store.archiveQuestions(r.ctx, "navi")
	if err != nil || len(archived) != 1 {
		t.Fatal(archived, err)
	}
	if _, err := r.store.db.Exec(`DELETE FROM inbox_question_events; DELETE FROM inbox_questions`); err != nil {
		t.Fatal(err)
	}
	if err := restoreQuestions(r.ctx, r.store.db, "navi", archived); err != nil {
		t.Fatal(err)
	}
	if q := r.kept(id); q.State != QuestionOpen || q.SnoozedUntil != nil || q.AskAgainAt != nil || q.timer != "" {
		t.Fatalf("restored = %+v", q)
	}
}

func (r *rig) ok(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}
