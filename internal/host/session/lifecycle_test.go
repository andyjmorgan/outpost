//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestCommittedQuestionSignals(t *testing.T) {
	r := newRig(t, false)
	sub, head, _, err := r.svc.Watch(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan struct{})
	sent := make(chan wire.HostLifecycleParams, 10)
	go func() {
		defer close(done)
		r.svc.followLifecycle(ctx, sub, head, map[string]lifecycleState{}, func(p wire.HostLifecycleParams) { sent <- p })
	}()
	defer func() { cancel(); <-done }()

	id := r.start("PRIVATE prompt")
	lastSeq := head
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "PRIVATE key", Kind: "question", Title: "PRIVATE question", Questions: []Question{{ID: "q", Text: "PRIVATE", FreeText: true}}}}
	sess := r.until(id, "operator question", func(s *Session) bool { return s.PendingRequest != nil })
	want := func(kind wire.Attention) {
		t.Helper()
		select {
		case p := <-sent:
			b, _ := json.Marshal(p)
			if p.Attention != kind || p.SessionID == nil || *p.SessionID != id || strings.Contains(string(b), "PRIVATE") || p.Seq <= lastSeq {
				t.Fatalf("signal %s", b)
			}
			if (kind == wire.AttentionQuestion || kind == wire.AttentionCleared) && wire.Val(p.RequestID, "") != sess.PendingRequest.ID ||
				kind == wire.AttentionCompleted && p.RequestID != nil {
				t.Fatalf("wrong request link: %s", b)
			}
			lastSeq = p.Seq
		case <-r.ctx.Done():
			t.Fatalf("no %s alert", kind)
		}
	}
	want(wire.AttentionQuestion)
	if wire.Val(r.svc.PendingPushRequest(ctx, id), "") != sess.PendingRequest.ID {
		t.Fatal("generic ping did not link the current request")
	}
	// A repeated session.updated while the request is pending must not re-alert.
	r.must(r.cmd(id, "session.rename", map[string]any{"title": "PRIVATE renamed"}))
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": sess.PendingRequest.ID, "answers": map[string][]string{"q": {"PRIVATE answer"}}}))
	// Answered: the alert for it can be taken back.
	want(wire.AttentionCleared)
	r.untilCalls(2)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	want(wire.AttentionCompleted)
	if r.svc.PendingPushRequest(ctx, id) != nil {
		t.Fatal("generic ping still links an answered request")
	}
}

// A request that goes away is taken back, whatever follows it: another request at once, or
// the session's removal.
func TestClearedSignals(t *testing.T) {
	const sid, other = "ses_9da6c920-0d50-4fc6-8d01-dee465e4f184", "my own session name"
	const first, second = "req_0123456789abcdef0123456789abcdef", "req_fedcba9876543210fedcba9876543210"
	state := func(req string) json.RawMessage {
		st := lifecycleState{Status: StatusRunning}
		if req != "" {
			st.PendingRequest = &PendingRef{ID: req, Kind: "command"}
		}
		b, _ := json.Marshal(st)
		return b
	}
	sub := &Subscriber{C: make(chan Event, 16)}
	sub.C <- Event{Seq: 1, Type: "session.updated", SessionID: sid, Entity: state(first)}
	// Still the same request: nothing to say.
	sub.C <- Event{Seq: 2, Type: "session.updated", SessionID: sid, Entity: state(first)}
	// Answered, and the agent asks for something else in the same step.
	sub.C <- Event{Seq: 3, Type: "session.updated", SessionID: sid, Entity: state(second)}
	sub.C <- Event{Seq: 4, Type: EventSessionRemoved, SessionID: sid}
	// A session the relay is told nothing of by name has nothing to take back either.
	sub.C <- Event{Seq: 5, Type: "session.updated", SessionID: other, Entity: state(first)}
	sub.C <- Event{Seq: 6, Type: "session.updated", SessionID: other, Entity: state("")}
	close(sub.C)
	var got []string
	(&Service{}).followLifecycle(t.Context(), sub, 0, map[string]lifecycleState{}, func(p wire.HostLifecycleParams) {
		got = append(got, string(p.Attention)+" "+wire.Val(p.RequestID, "-")+" "+wire.Val(p.SessionID, "-")+" "+strings.Repeat("i", int(p.Seq)))
	})
	want := []string{
		"approval " + first + " " + sid + " i",
		"cleared " + first + " " + sid + " iii",
		"approval " + second + " " + sid + " iii",
		"cleared " + second + " " + sid + " iiii",
		"approval - - iiiii",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sent:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A phone alert names its sender: a named agent by its name and https icon, any other session
// by its harness, never by its title, which is the person's own words.
func TestPushSender(t *testing.T) {
	r := newRig(t, false)
	plain := r.start("PRIVATE prompt")
	r.must(r.cmd(plain, "session.rename", map[string]any{"title": "PRIVATE title"}))
	if name, icon := r.svc.PushSender(r.ctx, plain); name != "fake" || icon != "" {
		t.Fatalf("plain session: %q %q", name, icon)
	}
	for _, tc := range []struct{ name, icon, wantName, wantIcon string }{
		{"DevOps", "https://s3.andrewmorgan.ai/mcp-icons/devops-256.png", "DevOps", "https://s3.andrewmorgan.ai/mcp-icons/devops-256.png"},
		{"Plain HTTP", "http://icons.example/a.png", "Plain HTTP", ""},
		{"No icon", "", "No icon", ""},
		{strings.Repeat("N", 80), " https://icons.example/a.png ", strings.Repeat("N", 63) + "…", "https://icons.example/a.png"},
	} {
		id := newID("agent")
		if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: tc.name, Job: "Ship", IconURL: tc.icon, Harness: "fake"}, "instructions"); err != nil {
			t.Fatal(err)
		}
		if name, icon := r.svc.PushSender(r.ctx, id); name != tc.wantName || icon != tc.wantIcon {
			t.Errorf("%s: %q %q", tc.name, name, icon)
		}
	}
	if name, icon := r.svc.PushSender(r.ctx, "ses_missing"); name != "" || icon != "" {
		t.Fatalf("missing session: %q %q", name, icon)
	}
}
