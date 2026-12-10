//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"strings"
	"testing"
)

// waitOn plays a turn that opens a request of kind and waits on the person for it.
func waitOn(r *rig, kind string) (id, reqID string) {
	r.t.Helper()
	id = r.start("work")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-" + id)}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	open := &RequestOpen{Key: "n-1", Kind: kind, Title: "Wait for me", Options: []Option{{Decision: "accept", Label: "Yes"}, {Decision: "decline", Label: "No"}}}
	if kind == "question" {
		open.Questions = []Question{{ID: "q1", Text: "Which database?", Options: []QuestionOption{{Label: "Postgres"}, {Label: "SQLite"}}}}
	}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: open}
	s := r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
	return id, s.PendingRequest.ID
}

// After a restart a question is still open and the session still says it needs the person;
// every other kind of request is closed with a notice that says why, and the session is left
// idle for a message to carry on. Nothing is handed to a harness by itself.
func TestRecoveryOfEachRequestKind(t *testing.T) {
	for _, kind := range requestKinds {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, false)
			id, reqID := waitOn(r, kind)
			r.restart()
			r.quiet()
			s, _ := r.store.Session(r.ctx, id)
			req, _ := r.store.Request(r.ctx, reqID)
			item, _ := r.store.Item(r.ctx, req.ItemID)
			turns, _ := r.store.Turns(r.ctx, id)
			if s.ActiveTurnID != nil || len(turns) != 1 || turns[0].Status != TurnInterrupted {
				t.Fatalf("after a restart the session has turn %v, turns %+v", s.ActiveTurnID, turns[0])
			}
			busy, _ := r.svc.Busy(r.ctx)
			needYou := busy.NeedYou
			if kind == "question" {
				if s.Status != StatusWaiting || s.PendingRequest == nil || s.PendingRequest.ID != reqID {
					t.Fatalf("the question's session is %s, pending %+v", s.Status, s.PendingRequest)
				}
				if req.Status != RequestPending || req.Answer != AnswerMessage || item.Status != ItemWaiting {
					t.Fatalf("the question is %s/%s, its card %s", req.Status, req.Answer, item.Status)
				}
				if n := r.notices(id); len(n) != 0 {
					t.Fatalf("notices: %q", n)
				}
				if needYou != 1 {
					t.Fatalf("the question does not hold an update back")
				}
				// Another restart leaves it as it is.
				r.restart()
				if s, _ = r.store.Session(r.ctx, id); s.Status != StatusWaiting || s.PendingRequest == nil {
					t.Fatalf("after a second restart: %s, pending %+v", s.Status, s.PendingRequest)
				}
				return
			}
			if s.Status != StatusIdle || s.PendingRequest != nil {
				t.Fatalf("the session is %s, pending %+v", s.Status, s.PendingRequest)
			}
			if req.Status != RequestExpired || req.Answer != AnswerNone || req.Resolution == nil || req.Resolution.By != "host" || item.Status != ItemInterrupted {
				t.Fatalf("the %s is %s/%s (%+v), its card %s", kind, req.Status, req.Answer, req.Resolution, item.Status)
			}
			n := r.notices(id)
			if len(n) != 1 || !strings.HasPrefix(n[0], "This machine restarted while the agent was waiting for you to ") {
				t.Fatalf("notices: %q", n)
			}
			if needYou != 0 {
				t.Fatalf("a closed %s still holds an update back", kind)
			}
			if _, err := r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "accept"}); code(err) != "conflict" {
				t.Fatalf("answering a closed %s: %v", kind, err)
			}
			// A message carries on.
			r.must(r.cmd(id, "turn.send", map[string]any{"text": "carry on"}))
			if got := r.startedWith(id, nil, 1); got[0] != "start:carry on" {
				t.Fatalf("the message went as %v", got)
			}
		})
	}
}

func TestTheNoticeNamesWhatWasLost(t *testing.T) {
	got := noticeRequestsLost([]*Request{{Kind: "command"}, {Kind: "command"}, {Kind: "plan"}, {Kind: "elicitation"}})
	if !strings.Contains(got, "to approve a command, review its plan and answer a tool server.") {
		t.Fatalf("notice: %q", got)
	}
}

// A message sent instead of answering a question left by a restart answers it: the card says
// what was said, and the new turn does not still wait on it.
func TestAMessageAnswersAQuestionLeftByARestart(t *testing.T) {
	r := newRig(t, false)
	id, reqID := waitOn(r, "question")
	r.restart()
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "use SQLite"}))
	if got := r.startedWith(id, nil, 1); got[0] != "start:use SQLite" {
		t.Fatalf("the message went as %v", got)
	}
	s, _ := r.store.Session(r.ctx, id)
	req, _ := r.store.Request(r.ctx, reqID)
	if s.Status != StatusStarting || s.PendingRequest != nil {
		t.Fatalf("the session is %s, pending %+v", s.Status, s.PendingRequest)
	}
	if req.Status != RequestResolved || req.Resolution == nil || req.Resolution.Feedback != "use SQLite" || req.Resolution.Decision != "accept" || req.Resolution.By != "user" {
		t.Fatalf("the question is %s, %+v", req.Status, req.Resolution)
	}
	if item, _ := r.store.Item(r.ctx, req.ItemID); item.Status != ItemCompleted {
		t.Fatalf("its card is %s", item.Status)
	}
}

// Skipping a question left by a restart, or stopping the session, stops it waiting.
func TestAQuestionLeftByARestartCanBePutDown(t *testing.T) {
	for _, how := range []string{"skip", "stop"} {
		t.Run(how, func(t *testing.T) {
			r := newRig(t, false)
			id, reqID := waitOn(r, "question")
			r.restart()
			if how == "skip" {
				r.must(r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "decline"}))
			} else {
				r.must(r.cmd(id, "turn.interrupt", map[string]any{}))
			}
			r.quiet()
			s, _ := r.store.Session(r.ctx, id)
			req, _ := r.store.Request(r.ctx, reqID)
			if s.Status != StatusIdle || s.PendingRequest != nil || req.Status == RequestPending {
				t.Fatalf("after %s the session is %s, pending %+v, the question %s", how, s.Status, s.PendingRequest, req.Status)
			}
		})
	}
}

// Messages queued behind the turn a restart cut short go next, and answer a question it left.
func TestAQueuedMessageGoesAheadOfAQuestionLeftByARestart(t *testing.T) {
	r := newRig(t, false)
	id, reqID := waitOn(r, "question")
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "and also this", "delivery": "queue"}))
	r.restart()
	if got := r.startedWith(id, nil, 1); got[0] != "start:and also this" {
		t.Fatalf("the queued message went as %v", got)
	}
	s, _ := r.store.Session(r.ctx, id)
	req, _ := r.store.Request(r.ctx, reqID)
	if s.PendingRequest != nil || req.Status != RequestResolved {
		t.Fatalf("pending %+v, the question %s", s.PendingRequest, req.Status)
	}
}

// A scheduled wake is not the person answering: it puts a question left by a restart down.
func TestAScheduledWakeDoesNotAnswerAQuestion(t *testing.T) {
	r := newRig(t, false)
	id, reqID := waitOn(r, "question")
	r.restart()
	s, _ := r.store.Session(r.ctx, id)
	s.Agent = &AgentProfile{Job: "watch", Revision: "rev"}
	r.seed([]any{s})
	if err := r.svc.queueScheduled(r.ctx, id, "time to check", Write{}); err != nil {
		t.Fatal(err)
	}
	req, _ := r.store.Request(r.ctx, reqID)
	if req.Status != RequestCancelled || req.Resolution == nil || req.Resolution.By != "host" {
		t.Fatalf("after a wake the question is %s, %+v", req.Status, req.Resolution)
	}
	if s, _ = r.store.Session(r.ctx, id); s.PendingRequest != nil {
		t.Fatalf("the session still waits on %+v", s.PendingRequest)
	}
}
