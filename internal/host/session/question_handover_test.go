//go:build unix

package session

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The agent a question is handed to, on this machine and on another of the owner's.
const (
	scoutSession = "agent_" + "5c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c00"
	otherSession = "agent_" + "0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef"
)

func scoutOn(device string) Allowed {
	return Allowed{Delegate: "outpost-local", Agent: true, AgentDevice: device, AgentSession: scoutSession, ClientID: "local:" + device}
}

func handTo(device string) map[string]any {
	return map[string]any{"hostId": device, "sessionId": scoutSession, "name": "Scout"}
}

func TestOnlyThePersonHandsAQuestionOver(t *testing.T) {
	r := answerRig(t)
	id := r.asks(fullAsk()).ID
	args := map[string]any{"questionId": id, "to": handTo("build-box")}
	// Neither an MCP client that may steer, nor an agent, nor the agent itself.
	for name, may := range map[string]Allowed{"a delegated key": delegate, "an agent": {Delegate: "outpost-local", Agent: true}, "the agent named": scoutOn("build-box")} {
		if err := r.question("question.delegate", may, args); code(err) != "forbidden" {
			t.Fatalf("%s handed a question over: %v", name, err)
		}
	}
	for name, to := range map[string]map[string]any{
		"no machine":         {"hostId": "", "sessionId": scoutSession, "name": "Scout"},
		"a made-up session":  {"hostId": "build-box", "sessionId": "scout", "name": "Scout"},
		"no name":            {"hostId": "build-box", "sessionId": scoutSession, "name": " "},
		"a name too long":    {"hostId": "build-box", "sessionId": scoutSession, "name": strings.Repeat("n", QuestionMaxDelegateNameRunes+1)},
		"the agent that ask": {"hostId": "build-box", "sessionId": "navi", "name": "Navi"},
	} {
		if err := r.question("question.delegate", person, map[string]any{"questionId": id, "to": to}); code(err) != "invalid" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if q := r.kept(id); q.Delegate != nil {
		t.Fatalf("delegate after refusals: %+v", q.Delegate)
	}

	sub := r.svc.inbox.subscribe()
	defer r.svc.inbox.unsubscribe(sub)
	r.ok(r.question("question.delegate", person, args))
	q := r.kept(id)
	if q.State != QuestionOpen || q.Delegate == nil || q.Delegate.HostID != "build-box" || q.Delegate.SessionID != scoutSession || q.Delegate.Name != "Scout" || q.Delegate.At.IsZero() {
		t.Fatalf("handed over = %+v, %+v", q, q.Delegate)
	}
	if e := <-sub.C; e.Type != wire.InboxEventTypeQuestionUpdated || e.Question == nil || e.Question.Delegate == nil || e.Question.Delegate.Name != "Scout" {
		t.Fatalf("event = %+v", e)
	}
	// The agent that asked is told nothing: nothing was decided.
	if texts := r.texts("navi"); len(texts) != 0 {
		t.Fatalf("the agent was given %q", texts)
	}
	// The same again changes nothing and adds no step.
	r.ok(r.question("question.delegate", person, args))
	// Taking it back, twice.
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": id}))
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": id}))
	if q := r.kept(id); q.Delegate != nil || q.wireCard().Delegate != nil {
		t.Fatalf("after taking back: %+v", q.Delegate)
	}
	want := "filed,handed_over,taken_back"
	if got := strings.Join(r.steps(id), ","); got != want {
		t.Fatalf("steps = %s, want %s", got, want)
	}
	events, _ := r.store.QuestionEvents(r.ctx, id)
	if e := events[1]; e.ActorKind != "user" || e.ActorName != "Chrome on studio-mac" || e.Detail != "to Scout" {
		t.Fatalf("handed over by %+v", e)
	}
	if e := events[2]; e.Detail != "from Scout" {
		t.Fatalf("taken back: %+v", e)
	}
	// Taken back, the agent may no longer answer.
	if err := r.question("question.answer", scoutOn("build-box"), map[string]any{"questionId": id, "revision": q.Revision, "option": "stay"}); code(err) != "forbidden" {
		t.Fatalf("answered after being taken back: %v", err)
	}
	// A closed question is not handed over.
	r.ok(r.question("question.drop", person, map[string]any{"questionId": id}))
	if err := r.question("question.delegate", person, args); code(err) != "conflict" || reason(err) != "closed" {
		t.Fatalf("handed over a closed question: %v", err)
	}
}

func TestOnlyTheAgentAQuestionWasHandedToAnswersIt(t *testing.T) {
	r := answerRig(t)
	filed := r.asks(fullAsk())
	second := r.asks(ask("evals/retire", "Retire the 8-bit build?"))
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": filed.ID, "to": handTo("build-box")}))
	args := map[string]any{"questionId": filed.ID, "revision": filed.Revision, "option": "stay", "text": "Shadow runs are too few."}

	for name, may := range map[string]Allowed{
		"another agent there":            {Delegate: "outpost-local", Agent: true, AgentDevice: "build-box", AgentSession: otherSession},
		"that session on another device": scoutOn("studio-mac"),
		"an agent nobody attributed":     {Delegate: "outpost-local", Agent: true, AgentDevice: "build-box"},
	} {
		for _, op := range []string{"question.answer", "question.drop", "question.snooze"} {
			if err := r.question(op, may, args); code(err) != "forbidden" {
				t.Fatalf("%s from %s: %v", op, name, err)
			}
		}
	}
	// And only that one question.
	if err := r.question("question.answer", scoutOn("build-box"), map[string]any{"questionId": second.ID, "revision": second.Revision, "option": "a"}); code(err) != "forbidden" {
		t.Fatalf("answered a question it was not handed: %v", err)
	}

	// Its answer is its own, whatever it says.
	args["by"], args["via"] = "user", "the person"
	r.ok(r.question("question.answer", scoutOn("build-box"), args))
	q := r.kept(filed.ID)
	if q.State != QuestionAnswered || q.Resolution.By != "delegate" || q.Resolution.Via != "Scout" || q.Resolution.ClientID != "local:build-box" {
		t.Fatalf("resolution: %+v", q.Resolution)
	}
	if q.wireCard().Delegate != nil {
		t.Fatal("a closed question still shows as handed over")
	}
	texts := r.texts("navi")
	block := texts[len(texts)-1]
	if !strings.Contains(block, `outcome="answered" by="delegate" via="Scout"`) || strings.Contains(block, "The person's") {
		t.Fatalf("block: %s", block)
	}
	events, _ := r.store.QuestionEvents(r.ctx, filed.ID)
	var answered InboxQuestionEvent
	for _, e := range events {
		if e.Type == "answered" {
			answered = e
		}
	}
	if answered.ActorKind != "delegate" || answered.ActorName != "Scout" || answered.ActorID != scoutSession {
		t.Fatalf("who answered: %+v", answered)
	}
}

func TestThePersonStillAnswersAQuestionTheyHandedOver(t *testing.T) {
	r, tm, _ := timeRig(t)
	filed := r.asks(fullAsk())
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": filed.ID, "to": handTo("build-box")}))
	// The agent may put it aside; the person brings it back and answers.
	r.ok(r.question("question.snooze", scoutOn("build-box"), map[string]any{"questionId": filed.ID, "until": hour(2)}))
	if q := r.kept(filed.ID); q.State != QuestionSnoozed || q.Delegate == nil || len(tm) != 1 {
		t.Fatalf("snoozed by the delegate = %+v", q)
	}
	events, _ := r.store.QuestionEvents(r.ctx, filed.ID)
	if e := events[len(events)-1]; e.Type != "snoozed" || e.ActorKind != "delegate" || e.ActorName != "Scout" {
		t.Fatalf("who snoozed: %+v", e)
	}
	r.ok(r.question("question.answer", person, map[string]any{"questionId": filed.ID, "revision": filed.Revision, "option": "switch"}))
	q := r.kept(filed.ID)
	if q.Resolution.By != "user" || q.Resolution.Via != "" {
		t.Fatalf("resolution: %+v", q.Resolution)
	}
	// The first answer wins.
	if err := r.question("question.answer", scoutOn("build-box"), map[string]any{"questionId": filed.ID, "revision": filed.Revision, "option": "stay"}); code(err) != "conflict" {
		t.Fatalf("a second answer: %v", err)
	}
}

func TestNewOptionsAreNotHandedOver(t *testing.T) {
	r := answerRig(t)
	filed := r.asks(fullAsk())
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": filed.ID, "to": handTo("build-box")}))
	// The same card, reworded, stays with the agent.
	changed := fullAsk()
	changed.Title = "Move nightly evals to the 4-bit build tonight?"
	if next := r.asks(changed); next.ID != filed.ID || r.kept(filed.ID).Delegate == nil {
		t.Fatalf("a reworded question lost its delegate: %+v", next)
	}
	// Other options are another question, which the person did not hand over.
	other := fullAsk()
	other.Options = append(other.Options, wire.QuestionOption{ID: "later", Label: "Ask me next week"})
	other.Recommended = nil
	next := r.asks(other)
	if next.ID == filed.ID || r.kept(next.ID).Delegate != nil {
		t.Fatalf("the replacement = %+v, delegate %+v", next, r.kept(next.ID).Delegate)
	}
}

// Through the client API: which agent is asking comes from the machine that attributed the
// call, never from what the caller writes.
func TestWhoAsksIsTheMachinesWord(t *testing.T) {
	r := answerRig(t)
	filed := r.asks(fullAsk())
	r.ok(r.question("question.delegate", person, map[string]any{"questionId": filed.ID, "to": handTo("studio-mac")}))
	n := 0
	send := func(caller rpc.Caller, op, callerSession string) error {
		n++
		args, _ := json.Marshal(map[string]any{"questionId": filed.ID, "revision": filed.Revision, "option": "stay"})
		cmd := map[string]any{"id": fmt.Sprintf("api-%d", n), "sessionId": "navi", "op": op, "args": json.RawMessage(args)}
		if callerSession != "" {
			cmd["callerSession"] = callerSession
		}
		router := rpc.NewRouter()
		r.svc.Register(router)
		h, _, _ := router.Lookup(wire.MethodCommand)
		raw, _ := json.Marshal(cmd)
		_, err := h(&rpc.Call{Ctx: r.ctx, Method: wire.MethodCommand, Params: raw, Caller: caller})
		return err
	}
	steer := []string{peer.ScopeView, peer.ScopeSteer}
	// A session on this machine cannot name itself another machine's agent.
	forbidden(t, "a local session claiming to be the agent", send(rpc.LocalSessionCaller("build-box", otherSession, steer), "question.answer", scoutSession))
	// Nor can a key: the field is another machine's alone.
	forbidden(t, "a delegated key naming an agent", send(rpc.Caller{Scopes: steer, Delegated: true, Name: peer.MCPName, Kind: rpc.CallerKey}, "question.delegate", scoutSession))
	// Another machine, for another of its sessions or for none.
	forbidden(t, "another session on that machine", send(peer.SiblingCaller("studio-mac", "steer"), "question.answer", otherSession))
	forbidden(t, "that machine for no session", send(peer.SiblingCaller("studio-mac", "steer"), "question.answer", ""))
	forbidden(t, "that session from a third machine", send(peer.SiblingCaller("attic-box", "steer"), "question.answer", scoutSession))
	// No machine hands a question over.
	forbidden(t, "another machine handing over", send(peer.SiblingCaller("studio-mac", "steer"), "question.delegate", scoutSession))
	if q := r.kept(filed.ID); q.State != QuestionOpen {
		t.Fatalf("state after refusals: %s", q.State)
	}
	// At view (#503) the hand-over is the grant: the same refusals hold for every other caller.
	forbidden(t, "another session on that machine at view", send(peer.SiblingCaller("studio-mac", "view"), "question.answer", otherSession))
	forbidden(t, "that machine at view for no session", send(peer.SiblingCaller("studio-mac", "view"), "question.drop", ""))
	forbidden(t, "that session from a third machine at view", send(peer.SiblingCaller("attic-box", "view"), "question.drop", scoutSession))
	if q := r.kept(filed.ID); q.State != QuestionOpen {
		t.Fatalf("state after refusals at view: %s", q.State)
	}
	if err := send(peer.SiblingCaller("studio-mac", "view"), "question.answer", scoutSession); err != nil {
		t.Fatal(err)
	}
	q := r.kept(filed.ID)
	if q.State != QuestionAnswered || q.Resolution.By != "delegate" || q.Resolution.Via != "Scout" || q.Resolution.ClientID != "sibling:studio-mac" {
		t.Fatalf("resolution: %+v", q.Resolution)
	}
}
