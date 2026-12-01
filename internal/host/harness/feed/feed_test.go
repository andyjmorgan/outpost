package feed

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func item(key, status string, streaming bool) session.AdapterEvent {
	body, _ := json.Marshal(map[string]any{"text": key, "streaming": streaming})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: "assistant_message", Status: status, Body: body}}
}

func drain(t *testing.T, f *Feed) []session.AdapterEvent {
	t.Helper()
	var out []session.AdapterEvent
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-f.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		case <-timeout:
			t.Fatalf("the feed never closed; got %d events", len(out))
		}
	}
}

// Many goroutines sending while the process ends: nothing panics, and the exit comes last.
func TestSendersRacingTheEnd(t *testing.T) {
	for round := 0; round < 200; round++ {
		f := New()
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					f.Send(item("a", session.ItemRunning, true))
					f.Send(session.AdapterEvent{Kind: session.EventMeta})
				}
			}()
		}
		go f.Finish(session.AdapterEvent{Kind: session.EventExit})
		got := drain(t, f)
		wg.Wait()
		f.Send(session.AdapterEvent{Kind: session.EventMeta}) // after the end: dropped, not a panic
		if len(got) == 0 || got[len(got)-1].Kind != session.EventExit {
			t.Fatalf("round %d: the exit was not last: %+v", round, got[len(got)-1])
		}
	}
}

// Nobody reading does not stop a sender: the reader of a CLI's output has to keep reading.
func TestASenderNeverWaits(t *testing.T) {
	f := New()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10000; i++ {
			f.Send(session.AdapterEvent{Kind: session.EventMeta})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a sender waited for a reader")
	}
	f.Stop()
	drain(t, f)
}

// What is sent under a hold arrives before the exit, even when the process ended first.
func TestAHoldKeepsTheExitLast(t *testing.T) {
	f := New()
	release := f.Hold()
	f.Finish(session.AdapterEvent{Kind: session.EventExit})
	f.Send(session.AdapterEvent{Kind: session.EventMeta})
	f.Send(item("s", session.ItemRunning, true))
	release()
	got := drain(t, f)
	if len(got) != 3 || got[0].Kind != session.EventMeta || got[1].Kind != session.EventItem || got[2].Kind != session.EventExit {
		t.Fatalf("events: %+v", got)
	}
}

// Streaming updates are coalesced, and released in order before anything else.
func TestStreamingIsCoalesced(t *testing.T) {
	f := New()
	f.Send(item("a", session.ItemRunning, true))
	f.Send(item("b", session.ItemRunning, true))
	f.Send(item("a", session.ItemRunning, true))
	f.Send(item("b", session.ItemCompleted, false))
	f.Finish(session.AdapterEvent{Kind: session.EventExit})
	got := drain(t, f)
	if len(got) != 3 || got[0].Item.Key != "a" || got[1].Item.Key != "b" || got[1].Item.Status != session.ItemCompleted || got[2].Kind != session.EventExit {
		t.Fatalf("events: %+v", got)
	}
}
