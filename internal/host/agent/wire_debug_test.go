//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/host/wire/sametest"
)

func TestDebugPageWritesWhatItDid(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 11, 12, 5, time.UTC)
	for _, p := range []debugPage{
		{First: 1, Last: 2, Frames: []wireFrame{{Seq: 1, At: at, Direction: "in", Raw: `{"b":1, "a":2}`, Omitted: 7}, {Seq: 2, At: at, Direction: "out"}}},
		{Frames: []wireFrame{}},
	} {
		sametest.JSON(t, "debug page", p, p.wire())
	}
}

func TestWireDebugCapture(t *testing.T) {
	d := &wireDebug{captures: make(map[debugKey]*capture)}
	r := rpc.NewRouter()
	d.register(r)
	handler, _, _ := r.Lookup(wire.MethodSessionDebug)
	browser, other := channel.NewMux(nil), channel.NewMux(nil)
	defer browser.Close()
	defer other.Close()
	call := func(mux *channel.Mux, id, action string, after int64) wire.SessionDebugPage {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"sessionId": id, "action": action, "after": after})
		out, err := handler(&rpc.Call{Mux: mux, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		page, _ := out.(wire.SessionDebugPage)
		return page
	}

	d.record("a", "in", []byte("before capture"))
	call(browser, "a", "prime", 0)
	d.record("a", "out", []byte(`{"id":1}`))
	call(browser, "a", "open", 0)
	call(other, "b", "open", 0)
	d.record("b", "in", []byte("other session"))
	for range 2 {
		d.record("a", "in", []byte(" malformed  "))
	}
	page := call(browser, "a", "read", 0)
	if page.First != 1 || page.Last != 3 || len(page.Frames) != 3 || page.Frames[0].Direction != "out" || page.Frames[1].Raw != " malformed  " || page.Frames[2].Raw != page.Frames[1].Raw {
		t.Fatalf("unexpected wire history: %+v", page)
	}
	if page := call(other, "a", "read", 0); len(page.Frames) != 0 {
		t.Fatal("capture crossed connections")
	}
	call(other, "a", "close", 0)
	if page := call(browser, "a", "read", 2); len(page.Frames) != 1 || page.Frames[0].Seq != 3 {
		t.Fatal("cursor or ownership lost")
	}

	for range debugFrames {
		d.record("a", "in", []byte("delta"))
	}
	page = call(browser, "a", "read", 0)
	if page.First != 4 || len(page.Frames) != debugFrames {
		t.Fatal("frame limit not applied")
	}
	d.record("a", "in", bytes.Repeat([]byte("x"), debugBytes+1))
	page = call(browser, "a", "read", 0)
	if len(page.Frames) != 1 || wire.Val(page.Frames[0].Omitted, 0) != 1 || len(page.Frames[0].Raw) != debugBytes {
		t.Fatal("oversize frame was not identified")
	}

	call(browser, "a", "close", 0)
	d.record("a", "in", []byte("after close"))
	if page := call(browser, "a", "read", 0); len(page.Frames) != 0 {
		t.Fatal("captured after close")
	}
	done := d.captures[debugKey{other, "b"}].done
	other.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("connection close kept a capture")
	}
}
