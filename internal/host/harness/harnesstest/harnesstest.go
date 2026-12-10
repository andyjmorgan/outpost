// Package harnesstest is what the harness adapters' tests share: a stand-in CLI's environment,
// and reading what a runtime sends.
package harnesstest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// Env is an adapter's environment with the stand-in CLIs in dir (relative to the test's
// package) first on PATH, a home of its own, and extra after them.
func Env(t testing.TB, dir string, extra ...string) func() []string {
	t.Helper()
	bin, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	env := append([]string{"PATH=" + bin + ":/bin:/usr/bin", "HOME=" + testdir.New(t)}, extra...)
	return func() []string { return env }
}

// Opener is the part of an adapter that Open uses.
type Opener interface {
	Open(context.Context, session.Session) (session.Runtime, error)
}

// Open opens s with an adapter, and closes the runtime when the test ends. The session's
// identity is the runtime's first event, which is left for the caller to read.
func Open(t testing.TB, a Opener, s session.Session) session.Runtime {
	t.Helper()
	rt, err := a.Open(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	CloseAfter(t, rt)
	return rt
}

// CloseAfter closes rt when the test ends, and waits until it has gone.
func CloseAfter(t testing.TB, rt session.Runtime) {
	t.Cleanup(func() {
		rt.Close()
		<-rt.Done()
		for range rt.Events() {
		}
	})
}

// Next is the runtime's next event.
func Next(t testing.TB, rt session.Runtime) session.AdapterEvent {
	t.Helper()
	select {
	case e, ok := <-rt.Events():
		if !ok {
			t.Fatal("early exit")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("missing event")
		return session.AdapterEvent{}
	}
}

// Until reads events up to the first one want accepts, which the turn must not end before.
func Until(t testing.TB, rt session.Runtime, want func(session.AdapterEvent) bool) session.AdapterEvent {
	t.Helper()
	for {
		if e := Next(t, rt); want(e) {
			return e
		} else if e.Kind == session.EventTurnEnded || e.Kind == session.EventExit {
			t.Fatalf("the turn ended first: %+v", e)
		}
	}
}

// Turn sends text and returns the turn's events, up to and including its end.
func Turn(t testing.TB, rt session.Runtime, text string) []session.AdapterEvent {
	t.Helper()
	if err := rt.StartTurn(session.TurnInput{Text: text}); err != nil {
		t.Fatal(err)
	}
	return Rest(t, rt, true)
}

// Rest reads to the end of the turn and returns its events, up to and including its end.
// start says the turn's start has not been read yet: it must come first, and is left out.
func Rest(t testing.TB, rt session.Runtime, start bool) []session.AdapterEvent {
	t.Helper()
	var events []session.AdapterEvent
	for {
		e := Next(t, rt)
		switch {
		case start:
			if e.Kind != session.EventTurnStarted {
				t.Fatalf("turn did not start: %+v", e)
			}
			start = false
			continue
		case e.Kind == session.EventTurnStarted, e.Kind == session.EventExit:
			t.Fatalf("turn did not end: %+v", e)
		}
		events = append(events, e)
		if e.Kind == session.EventTurnEnded {
			return events
		}
	}
}

// Said is the assistant text completed in events.
func Said(events []session.AdapterEvent) string {
	var b strings.Builder
	for _, e := range events {
		if e.Item != nil && e.Item.Type == "assistant_message" && e.Item.Status == session.ItemCompleted {
			var body struct{ Text string }
			_ = json.Unmarshal(e.Item.Body, &body)
			b.WriteString(body.Text)
		}
	}
	return b.String()
}

// Items is the last state of each item in events as "type status body", and the items' keys in
// the order they first appeared. Items of the types in skip are left out.
func Items(events []session.AdapterEvent, skip ...string) (order []string, last map[string]string) {
	last = map[string]string{}
	for _, e := range events {
		if e.Item == nil || slices.Contains(skip, e.Item.Type) {
			continue
		}
		if _, seen := last[e.Item.Key]; !seen {
			order = append(order, e.Item.Key)
		}
		last[e.Item.Key] = e.Item.Type + " " + e.Item.Status + " " + string(e.Item.Body)
	}
	return order, last
}
