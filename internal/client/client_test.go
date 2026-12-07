package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/client/clienttest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// dial pairs a client with the stand-in machine, whose side of the channel serve plays.
func dial(t *testing.T, o Options, serve func(*clienttest.Machine)) *Conn {
	t.Helper()
	key, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	t.Cleanup(func() { close(gone) })
	url, hostKey := clienttest.Serve(t, nil, func(m *clienttest.Machine) {
		serve(m)
		<-gone // the machine does not hang up: only what the client does ends the channel
	})
	o.Server, o.Token, o.HostID, o.HostKey, o.Static, o.Pattern = url, "t", clienttest.HostID, hostKey.Public, key, "IK"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func call(t *testing.T, c *Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Call(ctx, wire.MethodHostInfo, nil, nil); err != nil {
		t.Fatalf("a call after what the machine sent: %v", err)
	}
}

// A machine that answers one call more than once is heard once. The read loop does not wait on
// a call that has its answer: it would wait for ever, with the connection and all it holds.
func TestAnAnswerSentAgainIsDropped(t *testing.T) {
	req, id, _ := wire.NewRequest(wire.MethodHostInfo, nil)
	res, _ := wire.NewResult(req.ID, struct{}{})
	c := &Conn{pending: map[string]chan *wire.Message{id: make(chan *wire.Message, 1)}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 3 {
			c.dispatch(res)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the read loop is parked on a call that already has its answer")
	}
	if got := <-c.pending[id]; got != res {
		t.Fatal("the first answer was not kept")
	}

	// And on a real channel: the calls after it are still answered.
	live := dial(t, Options{}, func(m *clienttest.Machine) {
		for {
			req := m.NextCall()
			if req == nil {
				return
			}
			for range 50 {
				m.Answer(req, struct{}{})
			}
		}
	})
	for range 20 {
		call(t, live)
	}
}

func streamData(ch int64, offset, n int) wire.StreamDataParams {
	return wire.StreamDataParams{Channel: ch, Offset: int64(offset), Data: base64.StdEncoding.EncodeToString(make([]byte, n))}
}

// ended waits for the channel to end and returns why.
func ended(t *testing.T, c *Conn) string {
	t.Helper()
	select {
	case <-c.Done():
		return c.Err().Error()
	case <-time.After(10 * time.Second):
		t.Fatal("the channel stayed open, keeping all the machine sent")
	}
	return ""
}

// Nothing is taken out of a stream once received, so a machine can only send so much on one
// stream, on all of them together, and on so many streams: past that the channel ends.
func TestStreamsAreBounded(t *testing.T) {
	const chunk = 32 << 10
	flood := func(streams int) func(*clienttest.Machine) {
		return func(m *clienttest.Machine) {
			for offset := 0; ; offset += chunk {
				for ch := range streams {
					if !m.Notify(wire.MethodStreamData, streamData(int64(ch), offset, chunk)) {
						return
					}
				}
			}
		}
	}
	one := dial(t, Options{MaxStream: 8 * chunk, MaxStreams: 1 << 30}, flood(1))
	if why := ended(t, one); !strings.Contains(why, "of one stream") {
		t.Fatalf("one stream past its bound: %s", why)
	}
	if got := len(one.Stream(0).data); got != 8*chunk {
		t.Fatalf("%d bytes kept of a stream bounded at %d", got, 8*chunk)
	}
	all := dial(t, Options{MaxStream: 8 * chunk, MaxStreams: 20 * chunk}, flood(10))
	if why := ended(t, all); !strings.Contains(why, "of all its streams") {
		t.Fatalf("ten streams past the bound on them all: %s", why)
	}
	if all.streamBytes != 20*chunk {
		t.Fatalf("%d bytes kept of streams bounded at %d", all.streamBytes, 20*chunk)
	}
	many := dial(t, Options{}, func(m *clienttest.Machine) {
		for ch := int64(0); m.Notify(wire.MethodStreamEof, wire.StreamEOFParams{Channel: ch}); ch++ {
		}
	})
	if why := ended(t, many); !strings.Contains(why, "streams") || len(many.streams) != maxStreams {
		t.Fatalf("a machine opening streams without end: %s, %d kept", why, len(many.streams))
	}
	// A caller that names no bound has one all the same.
	if many.maxStream != DefaultMaxStream || many.maxStreams != DefaultMaxStreams {
		t.Fatalf("default bounds: %d, %d", many.maxStream, many.maxStreams)
	}
}

// A stream within its bounds arrives whole, and is acknowledged.
func TestAStreamWithinItsBoundsArrives(t *testing.T) {
	acked := make(chan int64, 1)
	c := dial(t, Options{MaxStream: 1 << 20}, func(m *clienttest.Machine) {
		m.Notify(wire.MethodStreamData, streamData(7, 0, 1000))
		m.Notify(wire.MethodStreamEof, wire.StreamEOFParams{Channel: 7, Offset: 1000})
		var ack wire.StreamACKParams
		if msg := m.Next(); msg != nil && msg.Method == wire.MethodStreamAck && json.Unmarshal(msg.Params, &ack) == nil {
			acked <- ack.Offset
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := c.Stream(7).Wait(ctx, c, func(_ []byte, eof bool) bool { return eof })
	if err != nil || len(data) != 1000 {
		t.Fatalf("%d bytes, %v", len(data), err)
	}
	select {
	case offset := <-acked:
		if offset != 1000 {
			t.Fatalf("acknowledged to %d", offset)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no acknowledgement")
	}
}

// Notifications nobody reads are kept up to a size, not only a count: the rest are dropped,
// the channel carries on, and what was kept is read in the order it came.
func TestUnreadNotificationsAreBoundedBySize(t *testing.T) {
	const each, sent = 1 << 20, 40 // 40 MiB, past the 32 MiB kept
	big := strings.Repeat("x", each)
	c := dial(t, Options{}, func(m *clienttest.Machine) {
		for i := range sent {
			if !m.Notify("test.note", map[string]any{"n": i, "pad": big}) {
				return
			}
		}
		for {
			req := m.NextCall()
			if req == nil || !m.Answer(req, struct{}{}) {
				return
			}
		}
	})
	call(t, c) // answered after every notification was sent
	c.nmu.Lock()
	kept, bytes := len(c.notes), c.noteBytes
	c.nmu.Unlock()
	if bytes > maxNotificationBytes || kept >= sent || kept < sent/2 {
		t.Fatalf("%d of %d notifications kept, %d bytes; the bound is %d", kept, sent, bytes, maxNotificationBytes)
	}
	for i := range kept {
		select {
		case msg := <-c.Notifications:
			var p struct{ N int }
			if json.Unmarshal(msg.Params, &p) != nil || p.N != i {
				t.Fatalf("notification %d read as %d", i, p.N)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("notification %d of %d was not delivered", i, kept)
		}
	}
	select {
	case msg := <-c.Notifications:
		t.Fatalf("a dropped notification was delivered: %.40s", msg.Params)
	case <-time.After(50 * time.Millisecond):
	}
	c.nmu.Lock()
	defer c.nmu.Unlock()
	if len(c.notes) != 0 || c.noteBytes != 0 {
		t.Fatalf("%d notifications and %d bytes still counted after all were read", len(c.notes), c.noteBytes)
	}
}

// A caller that only makes calls keeps nothing else a machine sends.
func TestCallsOnlyKeepsNothingUnasked(t *testing.T) {
	c := dial(t, Options{CallsOnly: true}, func(m *clienttest.Machine) {
		req := m.NextCall()
		if req == nil {
			return
		}
		m.Notify(wire.MethodStreamData, streamData(7, 0, 1000))
		m.Notify("test.note", map[string]any{"n": 1})
		m.Answer(req, struct{}{})
	})
	call(t, c) // answered after the stream data and the notification
	select {
	case msg := <-c.Notifications:
		t.Fatalf("a notification was kept: %s", msg.Method)
	case <-time.After(50 * time.Millisecond):
	}
	if len(c.streams) != 0 || c.streamBytes != 0 {
		t.Fatalf("%d streams, %d bytes kept", len(c.streams), c.streamBytes)
	}
}

// dialRelay is dial through a stand-in relay that behaves as r says. It returns the Conn, or
// the error Dial gave.
func dialRelay(t *testing.T, r *clienttest.Relay, serve func(*clienttest.Machine)) (*Conn, error) {
	t.Helper()
	key, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	t.Cleanup(func() { close(gone) })
	url, hostKey := clienttest.ServeRelay(t, nil, r, func(m *clienttest.Machine) {
		serve(m)
		<-gone
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, Options{Server: url, Token: "t", HostID: clienttest.HostID, HostKey: hostKey.Public, Static: key, Pattern: "IK"})
	if c != nil {
		t.Cleanup(c.Close)
	}
	return c, err
}

func answerAll(m *clienttest.Machine) {
	for {
		req := m.NextCall()
		if req == nil || !m.Answer(req, struct{}{}) {
			return
		}
	}
}

func reasonOf(err error) string {
	var ce *CloseError
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return fmt.Sprint(err)
}

// A dial refused with relay_moved is made again at once on a new socket, which lands at a
// process that stays. One refused every time gives up after a few sockets, and any other
// refusal is the answer.
func TestADialRefusedAsMovedIsMadeAgain(t *testing.T) {
	once := &clienttest.Relay{Refuse: func(n int) string {
		if n == 1 {
			return sc.ReasonRelayMoved
		}
		return ""
	}}
	c, err := dialRelay(t, once, answerAll)
	if err != nil {
		t.Fatalf("after one relay_moved: %v", err)
	}
	call(t, c)
	if n := once.Sockets.Load(); n != 2 {
		t.Fatalf("%d sockets opened", n)
	}

	always := &clienttest.Relay{Refuse: func(int) string { return sc.ReasonRelayMoved }}
	if _, err := dialRelay(t, always, answerAll); reasonOf(err) != sc.ReasonRelayMoved {
		t.Fatalf("refused every time: %v", err)
	}
	if n := always.Sockets.Load(); n != tries {
		t.Fatalf("%d sockets opened", n)
	}

	offline := &clienttest.Relay{Refuse: func(int) string { return sc.ReasonHostOffline }}
	if _, err := dialRelay(t, offline, answerAll); reasonOf(err) != sc.ReasonHostOffline {
		t.Fatalf("an offline machine: %v", err)
	}
	if n := offline.Sockets.Load(); n != 1 {
		t.Fatalf("%d sockets opened for an offline machine", n)
	}
}

// relay.relocate asks nothing of a connection: it carries on, and says nothing to the relay
// (the stand-in fails the test if the client sends it text). When the process stops, the
// socket closing with 4411 ends the connection as relay_moved, which the caller dials again.
// The relay ending the channel with relay_moved says the same.
func TestAProcessThatStopsEndsTheConnectionAsMoved(t *testing.T) {
	shut := make(chan struct{})
	c, err := dialRelay(t, &clienttest.Relay{}, func(m *clienttest.Machine) {
		m.Relay("relay.unknown", map[string]any{})
		m.Relay("relay.relocate", map[string]any{"withinSeconds": 30})
		req := m.NextCall()
		if req == nil || !m.Answer(req, struct{}{}) {
			return
		}
		<-shut
		m.Shut(CloseGoingAway)
	})
	if err != nil {
		t.Fatal(err)
	}
	call(t, c)
	close(shut)
	if why := ended(t, c); reasonOf(c.Err()) != sc.ReasonRelayMoved {
		t.Fatalf("after 4411: %s", why)
	}

	c, err = dialRelay(t, &clienttest.Relay{}, func(m *clienttest.Machine) {
		if m.NextCall() != nil {
			m.Close(sc.ReasonRelayMoved)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Call(ctx, wire.MethodHostInfo, nil, nil); reasonOf(err) != sc.ReasonRelayMoved {
		t.Fatalf("a call whose channel moved: %v", err)
	}
}
