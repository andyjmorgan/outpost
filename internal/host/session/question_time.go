package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// QuestionSnoozeCapability says the machine takes the question.snooze command and a time to
// ask again on questions.ask.
const QuestionSnoozeCapability = "questions.snooze"

const questionSnoozeOp = "question.snooze"

// The steps time adds to a question's history.
const (
	questionSnoozed = "snoozed"
	questionResumed = "resumed"
)

// questionTiming moves a waiting question between open and snoozed, or spends its time to ask
// again. It never closes one and never touches what the person is asked.
type questionTiming struct {
	state        string
	snoozedUntil *time.Time
	askAgainAt   *time.Time
	// timer is the cloud timer the question holds afterwards; empty with nothing to wait for.
	timer string
	// held, when set, is the timer the question must still hold: a timer going off acts only
	// on the question as it was when the timer was set.
	held string
}

func (t questionTiming) apply(ctx context.Context, tx queryer, id string, now time.Time) error {
	stamp := func(at *time.Time) *string {
		if at == nil {
			return nil
		}
		return ptr(ts(*at))
	}
	query := `UPDATE inbox_questions SET state=?, snoozed_until=?, ask_again_at=?, timer_token=?, updated_at=? WHERE id=? AND state IN ('open','snoozed')`
	args := []any{t.state, stamp(t.snoozedUntil), stamp(t.askAgainAt), t.timer, ts(now), id}
	if t.held != "" {
		query += ` AND timer_token=?`
		args = append(args, t.held)
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &Error{Code: "conflict", Message: "this question is already closed", Reason: "closed"}
	}
	return nil
}

// questionBy is who a person's command on a question is put down to: their own browser or
// app, or the delegated key it arrived under.
func questionBy(may Allowed) questionActor {
	by := questionActor{Kind: "user", ID: may.ClientID, Name: may.ClientName}
	if may.Delegate != "" {
		by.Kind = "delegate"
		if by.Name == "" {
			by.Name = may.Delegate
		}
	}
	return by
}

// withdrawUnheld withdraws the cloud timers no waiting question holds any more.
func (s *Service) withdrawUnheld(ctx context.Context, tokens ...string) {
	for _, token := range tokens {
		if token == "" {
			continue
		}
		var held int
		if err := s.store.db.QueryRowContext(ctx, `SELECT count(*) FROM inbox_questions WHERE timer_token=? AND state IN ('open','snoozed')`, token).Scan(&held); err != nil || held > 0 {
			continue
		}
		s.withdraw(ctx, token)
	}
}

// alertQuestion tells the person about a question, and records that it did.
func (s *Service) alertQuestion(ctx context.Context, q InboxQuestion) {
	if s.NotifyQuestion == nil {
		return
	}
	if err := s.NotifyQuestion(ctx, QuestionAlert{SessionID: q.SessionID, QuestionID: q.ID, Message: q.Message, Title: q.Title, Body: questionNote(q)}); err != nil {
		s.Logf("questions: alerting the owner about %s: %v", q.ID, err)
	} else if err := s.store.AddQuestionEvent(ctx, q.ID, time.Now(), questionAlerted, questionActor{Kind: "host"}, ""); err != nil {
		s.Logf("questions: recording the alert for %s: %v", q.ID, err)
	}
}

// snoozeQuestion puts a waiting question aside until a time (question.snooze { questionId,
// until }), or brings a snoozed one back at once (no until). The agent is not told: nothing
// was decided. The cloud timer is registered before the write, as a reminder's is, and
// withdrawn if the write does not happen.
func (s *Service) snoozeQuestion(ctx context.Context, cmd Command, may Allowed) (seq int64, err error) {
	// The same people as an answer: never a named agent, never another machine.
	if may.Agent {
		return 0, errf("forbidden", "only the person, or an MCP client they allowed to steer, snoozes a question")
	}
	var a struct {
		QuestionID string     `json:"questionId"`
		Until      *time.Time `json:"until"`
	}
	if len(cmd.Args) > 0 && json.Unmarshal(cmd.Args, &a) != nil {
		return 0, errf("invalid", "bad arguments")
	}
	now := time.Now().UTC()
	if a.Until != nil && !a.Until.After(now) {
		return 0, errf("invalid", "choose a time in the future")
	}
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	q, err := s.store.Question(ctx, strings.TrimSpace(a.QuestionID))
	if err != nil {
		return 0, err
	}
	if q == nil || q.SessionID != cmd.SessionID {
		return 0, errf("not_found", "no such question in this session")
	}
	if !q.Open() {
		return 0, &Error{Code: "conflict", Message: "this question has already been " + q.State, Reason: "closed"}
	}
	by := questionBy(may)
	next := questionTiming{state: QuestionSnoozed, askAgainAt: q.AskAgainAt}
	step := questionStep{typ: questionSnoozed, by: by}
	due := a.Until
	if a.Until != nil {
		next.snoozedUntil = ptr(a.Until.UTC())
		step.detail = "until " + ts(*next.snoozedUntil)
	} else {
		if q.State != QuestionSnoozed {
			return 0, errf("conflict", "this question is not snoozed")
		}
		next.state, step.typ = QuestionOpen, questionResumed
		// Back in the list, its own time to ask again counts once more, if still ahead.
		if q.AskAgainAt != nil && q.AskAgainAt.After(now) {
			due = q.AskAgainAt
		} else {
			next.askAgainAt = nil
		}
	}
	if due != nil {
		if s.ChangeWake == nil {
			return 0, errNoScheduler
		}
		next.timer = wire.NewUUID()
		if err := s.ChangeWake(ctx, next.timer, due); err != nil {
			return 0, err
		}
	}
	seq, err = s.commit(ctx, Write{
		Receipt:   &Receipt{CommandID: cmd.ID, SessionID: cmd.SessionID, Op: cmd.Op},
		questions: []questionWrite{{id: q.ID, timing: &next, steps: []questionStep{step}}},
	})
	if err != nil {
		if next.timer != "" {
			s.withdraw(ctx, next.timer)
		}
		return 0, err
	}
	if q.timer != "" {
		s.withdraw(ctx, q.timer)
	}
	if fresh, _ := s.store.Question(ctx, q.ID); fresh != nil {
		s.inbox.publish(questionEvent(wire.InboxEventTypeQuestionUpdated, *fresh))
	}
	if next.state == QuestionSnoozed {
		// Put aside, it is no longer something to answer now: the note left for it goes too.
		s.dropQuestionNotes(q.ID)
	}
	return seq, nil
}

// deliverQuestionTimer goes off for a waiting question's timer: a snooze that has ended, or
// its time to ask again. Either way the question is open and the person is alerted, once.
// It reports false when the token is no waiting question's.
func (s *Service) deliverQuestionTimer(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	qs, err := queryQuestions(ctx, s.store.db, `WHERE timer_token=? AND state IN ('open','snoozed')`, token)
	if err != nil {
		return true, err
	}
	if len(qs) == 0 {
		return false, nil
	}
	q := qs[0]
	now := time.Now().UTC()
	due := q.due()
	if due == nil {
		return true, nil
	}
	if err := notDue("question", *due, now); err != nil {
		return true, err
	}
	next := questionTiming{state: QuestionOpen, held: token}
	var steps []questionStep
	if q.State == QuestionSnoozed {
		steps = append(steps, questionStep{typ: questionResumed, by: questionActor{Kind: "host"}, detail: "the snooze ended"})
		// A time to ask again that is still ahead gets its own timer now. One that passed
		// during the snooze is spent: coming back is the alert.
		if q.AskAgainAt != nil && q.AskAgainAt.After(now) && s.ChangeWake != nil {
			next.askAgainAt, next.timer = q.AskAgainAt, wire.NewUUID()
			if err := s.ChangeWake(ctx, next.timer, next.askAgainAt); err != nil {
				return true, err
			}
		}
	}
	if _, err := s.commit(ctx, Write{questions: []questionWrite{{id: q.ID, timing: &next, steps: steps}}}); err != nil {
		if next.timer != "" {
			s.withdraw(ctx, next.timer)
		}
		var e *Error
		if errors.As(err, &e) && e.Code == "conflict" {
			// Closed, or its timer moved, while this one was on its way.
			return true, nil
		}
		return true, err
	}
	fresh, err := s.store.Question(ctx, q.ID)
	if err != nil || fresh == nil {
		return true, err
	}
	s.inbox.publish(questionEvent(wire.InboxEventTypeQuestionUpdated, *fresh))
	s.alertQuestion(ctx, *fresh)
	return true, nil
}
