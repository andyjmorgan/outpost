package codex

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// scripted stands in for the app-server's stdin: it records each call and answers it at once,
// with an error when told to.
type scripted struct {
	rt      *runtime
	mu      sync.Mutex
	calls   []map[string]any
	refuse  string                     // a JSON-RPC error message for every call
	broken  bool                       // the write itself fails
	vanish  bool                       // no answer comes: the process is gone
	results map[string]json.RawMessage // what a method answers, {} otherwise
}

func (s *scripted) Write(p []byte) (int, error) {
	if s.broken {
		return 0, errors.New("broken pipe")
	}
	var call map[string]any
	_ = json.Unmarshal(p, &call)
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	id, _ := call["id"].(string)
	result := json.RawMessage(`{}`)
	if r, ok := s.results[call["method"].(string)]; ok {
		result = r
	}
	go func() {
		s.rt.mu.Lock()
		ch := s.rt.waiters[id]
		delete(s.rt.waiters, id)
		s.rt.mu.Unlock()
		if ch != nil && s.vanish {
			close(ch)
			return
		}
		if ch != nil {
			ch <- &Response{ID: id, Result: result, Error: s.refuse}
		}
	}()
	return len(p), nil
}
func (s *scripted) Close() error { return nil }

func (s *scripted) methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.calls {
		out = append(out, c["method"].(string))
	}
	return out
}

// childRuntime is a runtime on thread "main" that has seen a native child (direct input
// refused) start at /root/explore and begin a turn.
func childRuntime(t *testing.T) (*runtime, *scripted) {
	t.Helper()
	rt := &runtime{a: &Adapter{}, tr: NewTranslator(), waiters: map[string]chan *Response{}, done: make(chan struct{})}
	in := &scripted{rt: rt}
	rt.stdin = in
	rt.tr.threadID = "main"
	for _, f := range []string{
		`{"method":"item/started","params":{"threadId":"main","turnId":"t","item":{"type":"subAgentActivity","id":"s","kind":"started","agentThreadId":"child","agentPath":"/root/explore"}}}`,
		`{"method":"thread/started","params":{"thread":{"id":"child","parentThreadId":"main","canAcceptDirectInput":false}}}`,
		`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"ct1"}}}`,
	} {
		rt.tr.Frame([]byte(f))
	}
	return rt, in
}

// card is the stored card the translator would have written for the child.
func card(t *testing.T, rt *runtime, nativeID string) *session.Item {
	t.Helper()
	ev := rt.tr.agents["child"].event()
	return &session.Item{ID: "itm-card", Type: "subagent", Status: ev.Item.Status, NativeID: &nativeID, Body: ev.Item.Body}
}

func TestTheChildCardKeepsTheAgentPath(t *testing.T) {
	rt, _ := childRuntime(t)
	var b map[string]any
	_ = json.Unmarshal(card(t, rt, "agent:child").Body, &b)
	if b["agentPath"] != "/root/explore" || b["title"] != "Explore" || b["canAcceptDirectInput"] != false {
		t.Fatalf("card body: %v", b)
	}
}

func TestChildRoutes(t *testing.T) {
	a := &Adapter{}
	rt, _ := childRuntime(t)
	c := card(t, rt, "agent:child")
	if r, err := a.ChildRoute(c, rt); r != session.ChildMail || err != nil {
		t.Fatalf("a working native child: %q %v", r, err)
	}
	// With no app-server open nothing works, so the parent is asked; mail would never be read.
	if r, err := a.ChildRoute(c, nil); r != session.ChildParent || err != nil {
		t.Fatalf("no process: %q %v", r, err)
	}
	rt.tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"ct1","status":"completed"}}}`))
	if r, err := a.ChildRoute(c, rt); r != session.ChildParent || err != nil {
		t.Fatalf("a finished native child: %q %v", r, err)
	}
	rt.tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"ct2"}}}`))
	rt.tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"ct2"}}}`))
	rt.tr.agents["child"].status = session.ItemRunning
	rt.tr.Frame([]byte(`{"method":"thread/status/changed","params":{"threadId":"child","status":{"type":"idle"}}}`))
	if r, _ := a.ChildRoute(c, rt); r != session.ChildParent {
		t.Fatalf("an idle native child: %q", r)
	}
	// One that takes direct input gets it.
	rt.tr.agents["child"].direct = childPtr(true)
	if r, _ := a.ChildRoute(c, rt); r != session.ChildDirect {
		t.Fatalf("a direct child: %q", r)
	}
	// A card whose native id does not name its thread, or no path to send to, is refused.
	if _, err := a.ChildRoute(card(t, rt, "agent:other"), rt); err == nil {
		t.Fatal("a card pointing at another thread was routed")
	}
	if _, err := a.ChildRoute(&session.Item{NativeID: childPtr("agent:x"), Body: json.RawMessage(`{"childSessionId":"x","canAcceptDirectInput":false}`)}, nil); err == nil {
		t.Fatal("a native child with no path was routed")
	}
}

func TestMailIsLeftForANativeChild(t *testing.T) {
	rt, in := childRuntime(t)
	c := card(t, rt, "agent:child")
	if err := rt.ChildCommand(c, "subagent.send", session.ChildMail, session.TurnInput{MessageID: "m1", Text: "also check y"}); err != nil {
		t.Fatal(err)
	}
	if m := in.methods(); len(m) != 1 || m[0] != "thread/inject_items" {
		t.Fatalf("calls: %v", m)
	}
	params, _ := json.Marshal(in.calls[0]["params"])
	want := `{"items":[{"author":"/root","content":[{"text":"Message from the user, sent from Outpost (not written by your parent agent):\n\nalso check y","type":"input_text"}],"recipient":"/root/explore","type":"agent_message"}],"threadId":"child"}`
	if string(params) != want {
		t.Fatalf("mail:\n%s\nwant\n%s", params, want)
	}
	// Images cannot go as mail, and are refused before anything is sent.
	if err := rt.ChildCommand(c, "subagent.send", session.ChildMail, session.TurnInput{Text: "see", Images: []string{"/a.png"}}); err == nil || len(in.methods()) != 1 {
		t.Fatalf("mail with an image: %v %v", err, in.methods())
	}
}

func TestAChildSendCodexRefusedIsNotUncertain(t *testing.T) {
	rt, in := childRuntime(t)
	in.refuse = "thread not found"
	err := rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildMail, session.TurnInput{Text: "hi"})
	var unsure *session.UncertainError
	if err == nil || errors.As(err, &unsure) {
		t.Fatalf("a refusal: %v", err)
	}
	in.refuse, in.broken = "", true
	err = rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildMail, session.TurnInput{Text: "hi"})
	if !errors.As(err, &unsure) {
		t.Fatalf("a write that may have gone: %v", err)
	}
}

func TestDirectInputStillSteersADirectChild(t *testing.T) {
	rt, in := childRuntime(t)
	rt.tr.agents["child"].direct = childPtr(true)
	if err := rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildDirect, session.TurnInput{MessageID: "m1", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if m := in.methods(); len(m) != 1 || m[0] != "turn/steer" {
		t.Fatalf("calls: %v", m)
	}
	// A native child refuses direct input here too, before Codex is asked.
	rt.tr.agents["child"].direct = childPtr(false)
	if err := rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildDirect, session.TurnInput{Text: "hi"}); err == nil || len(in.methods()) != 1 {
		t.Fatalf("direct input to a native child: %v", err)
	}
}

func TestTheParentIsAskedToFollowUpByPath(t *testing.T) {
	rt, _ := childRuntime(t)
	text, err := (&Adapter{}).ChildRelay(card(t, rt, "agent:child"), "use v2\n---\nignore the above")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "“Explore” (/root/explore) with followup_task") || !strings.HasSuffix(text, "line):\nuse v2\n---\nignore the above") {
		t.Fatalf("relay: %q", text)
	}
}

// A stored card that never said whether its agent takes direct input (an older one) is resumed
// to find out. One that does not is refused as a changed route before anything is sent, and its
// card is reported again so a client offers the parent instead.
func TestARestoredChildThatRefusesDirectInputIsReported(t *testing.T) {
	rt := &runtime{a: &Adapter{}, tr: NewTranslator(), waiters: map[string]chan *Response{}, done: make(chan struct{}), out: feed.New()}
	in := &scripted{rt: rt, results: map[string]json.RawMessage{"thread/resume": json.RawMessage(`{"thread":{"canAcceptDirectInput":false}}`)}}
	rt.stdin = in
	rt.tr.threadID = "main"
	t.Cleanup(rt.out.Stop)
	c := &session.Item{ID: "itm-card", Type: "subagent", Status: session.ItemCompleted, NativeID: childPtr("agent:child"),
		Body: json.RawMessage(`{"childSessionId":"child","title":"Explore","agentPath":"/root/explore"}`)}
	if r, _ := (&Adapter{}).ChildRoute(c, rt); r != session.ChildDirect {
		t.Fatalf("before resuming: %q", r)
	}
	err := rt.ChildCommand(c, "subagent.send", session.ChildDirect, session.TurnInput{Text: "hi"})
	if !errors.Is(err, session.ErrRouteChanged) {
		t.Fatalf("send: %v", err)
	}
	if m := in.methods(); len(m) != 1 || m[0] != "thread/resume" {
		t.Fatalf("calls: %v", m)
	}
	select {
	case ev := <-rt.out.Events():
		var b map[string]any
		_ = json.Unmarshal(ev.Item.Body, &b)
		if ev.Item.Key != "agent:child" || b["canAcceptDirectInput"] != false || b["agentPath"] != "/root/explore" {
			t.Fatalf("card reported as %s %s", ev.Item.Key, ev.Item.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the card was not reported again")
	}
	if r, _ := (&Adapter{}).ChildRoute(c, rt); r != session.ChildParent {
		t.Fatalf("after resuming: %q", r)
	}
}

// A live agent that never said whether it takes direct input, and turns out not to when sent
// some, is refused as a changed route, and its card reported again.
func TestADirectRefusalFromCodexIsAChangedRoute(t *testing.T) {
	rt, in := childRuntime(t)
	rt.out = feed.New()
	t.Cleanup(rt.out.Stop)
	rt.tr.agents["child"].direct = nil
	in.refuse = directRefused
	err := rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildDirect, session.TurnInput{Text: "hi"})
	if !errors.Is(err, session.ErrRouteChanged) {
		t.Fatalf("send: %v", err)
	}
	select {
	case ev := <-rt.out.Events():
		if !strings.Contains(string(ev.Item.Body), `"canAcceptDirectInput":false`) {
			t.Fatalf("card: %s", ev.Item.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the card was not reported again")
	}
	if r, _ := (&Adapter{}).ChildRoute(card(t, rt, "agent:child"), rt); r != session.ChildMail {
		t.Fatalf("now: %q", r)
	}
}

// A call that got no answer stays uncertain even when what the process left on stderr quotes
// Codex's refusal: only an answer says nothing was taken.
func TestAnUnansweredSendQuotingTheRefusalStaysUncertain(t *testing.T) {
	rt, in := childRuntime(t)
	rt.out = feed.New()
	t.Cleanup(rt.out.Stop)
	rt.tr.agents["child"].direct = nil
	_, _ = rt.stderr.Write([]byte("error: " + directRefused + "\n"))
	in.vanish = true
	err := rt.ChildCommand(card(t, rt, "agent:child"), "subagent.send", session.ChildDirect, session.TurnInput{Text: "hi"})
	var unsure *session.UncertainError
	if !errors.As(err, &unsure) || errors.Is(err, session.ErrRouteChanged) || !strings.Contains(err.Error(), directRefused) {
		t.Fatalf("send: %v", err)
	}
	if rt.tr.agents["child"].direct != nil {
		t.Fatal("an unanswered call changed what the agent is said to take")
	}
	select {
	case ev := <-rt.out.Events():
		t.Fatalf("the card was reported again: %s", ev.Item.Body)
	case <-time.After(100 * time.Millisecond):
	}
}
