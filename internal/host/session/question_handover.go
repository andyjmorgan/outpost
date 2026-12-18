package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// QuestionDelegateCapability says the machine takes the question.delegate command, and an
// answer from the agent a question was handed to.
const QuestionDelegateCapability = "questions.delegate"

const questionDelegateOp = "question.delegate"

// Steps of a question's history that handing over adds.
const (
	questionHandedOver = "handed_over"
	questionTakenBack  = "taken_back"
)

// QuestionMaxDelegateNameRunes bounds the name a question's delegate is recorded under.
const QuestionMaxDelegateNameRunes = 80

// QuestionDelegate is the named agent the person handed a question to: the one agent that may
// answer, drop or snooze it for them. The name is the person's app's, sent under the person's
// own key, and is what the answer's via says.
type QuestionDelegate struct {
	HostID    string    `json:"hostId"`
	SessionID string    `json:"sessionId"`
	Name      string    `json:"name"`
	At        time.Time `json:"at"`
}

func (d *QuestionDelegate) wire() *wire.QuestionDelegate {
	if d == nil {
		return nil
	}
	return &wire.QuestionDelegate{HostID: d.HostID, SessionID: d.SessionID, Name: d.Name, At: wire.Time(d.At)}
}

// stored is the delegate as its column keeps it: JSON, or empty with none.
func (d *QuestionDelegate) stored() string {
	if d == nil {
		return ""
	}
	raw, _ := json.Marshal(d)
	return string(raw)
}

func (d *QuestionDelegate) same(o *QuestionDelegate) bool {
	if d == nil || o == nil {
		return d == o
	}
	return d.HostID == o.HostID && d.SessionID == o.SessionID && d.Name == o.Name
}

// handedTo reports whether the caller is the agent the question was handed to: the session
// its own machine attributed the call to, on the machine the person named.
func (q InboxQuestion) handedTo(may Allowed) bool {
	d := q.Delegate
	return d != nil && may.Agent && may.AgentSession != "" && may.AgentSession == d.SessionID && may.AgentDevice == d.HostID
}

// questionDecider is who an answer, a drop or a snooze is put down to, and whether the caller
// may send one at all. The person's own apps and an MCP client they allowed to steer always
// may. A named agent may only for the question handed to it, and what it decides is its own:
// via is its name, never the person's.
func questionDecider(q InboxQuestion, may Allowed) (by questionActor, via string, ok bool) {
	if !may.Agent {
		return questionBy(may), may.Delegate, true
	}
	if !q.handedTo(may) {
		return questionActor{}, "", false
	}
	return questionActor{Kind: "delegate", ID: may.AgentSession, Name: q.Delegate.Name}, q.Delegate.Name, true
}

// errNotTheDecider refuses a named agent a question that was not handed to it.
func errNotTheDecider(what string) error {
	return errf("forbidden", "only the person, an MCP client they allowed to steer, or the agent they handed this question to %s it", what)
}

// questionHanding sets or clears a waiting question's delegate.
type questionHanding struct{ delegate *QuestionDelegate }

func (h questionHanding) apply(ctx context.Context, tx queryer, id string, now time.Time) error {
	res, err := tx.ExecContext(ctx, `UPDATE inbox_questions SET delegate=?, updated_at=? WHERE id=? AND state IN ('open','snoozed')`,
		h.delegate.stored(), ts(now), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &Error{Code: "conflict", Message: "this question is already closed", Reason: "closed"}
	}
	return nil
}

// delegateQuestion hands a waiting question to another of the person's named agents
// (question.delegate { questionId, to: { hostId, sessionId, name } }), or takes it back (no
// to). Only the person's own apps may: this is the one way an agent gains the right to answer
// for them, and it is for this one question. The question stays open, and the person can
// still answer it themselves.
func (s *Service) delegateQuestion(ctx context.Context, cmd Command, may Allowed) (int64, error) {
	if may.Agent || may.Delegate != "" {
		return 0, errf("forbidden", "only the person hands a question to an agent, from their own app")
	}
	var a struct {
		QuestionID string `json:"questionId"`
		To         *struct {
			HostID    string `json:"hostId"`
			SessionID string `json:"sessionId"`
			Name      string `json:"name"`
		} `json:"to"`
	}
	if len(cmd.Args) > 0 && json.Unmarshal(cmd.Args, &a) != nil {
		return 0, errf("invalid", "bad arguments")
	}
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
	now := time.Now().UTC()
	var next *QuestionDelegate
	step := questionStep{typ: questionTakenBack, by: questionBy(may)}
	if q.Delegate != nil {
		step.detail = clipDetail("from " + q.Delegate.Name)
	}
	if a.To != nil {
		name := strings.TrimSpace(a.To.Name)
		host := strings.TrimSpace(a.To.HostID)
		switch {
		case a.To.SessionID == q.SessionID:
			return 0, errf("invalid", "the agent that asked cannot decide its own question")
		case host == "" || len(host) > 128 || !wire.IsOpaqueSessionID(a.To.SessionID):
			return 0, errf("invalid", "name the agent's machine and its session")
		case name == "" || utf8.RuneCountInString(name) > QuestionMaxDelegateNameRunes:
			return 0, errf("invalid", "the agent's name is 1 to 80 characters")
		}
		next = &QuestionDelegate{HostID: host, SessionID: a.To.SessionID, Name: name, At: now}
		step = questionStep{typ: questionHandedOver, by: questionBy(may), detail: clipDetail("to " + name)}
	}
	w := Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: cmd.SessionID, Op: cmd.Op}}
	if !q.Delegate.same(next) {
		w.questions = []questionWrite{{id: q.ID, handing: &questionHanding{delegate: next}, steps: []questionStep{step}}}
	}
	seq, err := s.commit(ctx, w)
	if err != nil {
		return 0, err
	}
	if fresh, _ := s.store.Question(ctx, q.ID); fresh != nil && len(w.questions) > 0 {
		s.inbox.publish(questionEvent(wire.InboxEventTypeQuestionUpdated, *fresh))
	}
	return seq, nil
}
