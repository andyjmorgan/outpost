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
			if kind == wire.AttentionQuestion && wire.Val(p.RequestID, "") != sess.PendingRequest.ID ||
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
	r.untilCalls(2)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	want(wire.AttentionCompleted)
	if r.svc.PendingPushRequest(ctx, id) != nil {
		t.Fatal("generic ping still links an answered request")
	}
}
