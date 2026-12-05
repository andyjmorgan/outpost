package conn_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// peers records what the agent does with its clients' channels.
type peers struct {
	attached, detached atomic.Int64
	mu                 sync.Mutex
	frames             []string
}

func (p *peers) Attach(func([]byte) error) { p.attached.Add(1) }
func (p *peers) Detach()                   { p.detached.Add(1) }
func (p *peers) HandleFrame(frame []byte) {
	p.mu.Lock()
	p.frames = append(p.frames, string(frame))
	p.mu.Unlock()
}

func (p *peers) got(frame string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.frames {
		if f == frame {
			return true
		}
	}
	return false
}

// move is an agent on a fake relay, about to be asked to move.
type move struct {
	t            *testing.T
	ctx          context.Context
	hub          *hubtest.Hub
	peers        *peers
	disconnected atomic.Int64
	first        *hubtest.Host
}

func newMove(t *testing.T) *move {
	t.Helper()
	m := &move{t: t, hub: hubtest.New(), peers: &peers{}}
	t.Cleanup(m.hub.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	m.ctx = ctx
	client := conn.New(conn.Config{
		URL: m.hub.URL, DeviceID: "d", Peers: m.peers,
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
		Backoff: []time.Duration{50 * time.Millisecond},
		OnState: func(state string, _ error) {
			if state == conn.StateDisconnected {
				m.disconnected.Add(1)
			}
		},
		Logf: t.Logf,
	})
	done := make(chan struct{})
	go func() { _ = client.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	m.first = m.next(5 * time.Second)
	return m
}

// next is the agent's next connection, once it has said hello.
func (m *move) next(within time.Duration) *hubtest.Host {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(m.ctx, within)
	defer cancel()
	h, err := m.hub.Next(ctx)
	if err != nil {
		m.t.Fatalf("no connection from the agent within %s", within)
	}
	if _, err := h.WaitHello(ctx); err != nil {
		m.t.Fatal(err)
	}
	return h
}

// none fails if the agent connects again within d.
func (m *move) none(d time.Duration) {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(m.ctx, d)
	defer cancel()
	if _, err := m.hub.Next(ctx); err == nil {
		m.t.Fatal("the agent opened a connection it had no reason to")
	}
}

// relocate asks the agent to move, on h. The agent waits up to a sixth of the time before it
// starts, so that machines do not all arrive together.
func (m *move) relocate(h *hubtest.Host) {
	m.t.Helper()
	if err := h.Notify(wire.MethodHostRelocate, wire.HostRelocateParams{WithinSeconds: 3}); err != nil {
		m.t.Fatal(err)
	}
}

func (m *move) handled(h *hubtest.Host, frame string) {
	m.t.Helper()
	if err := h.SendBinary([]byte(frame)); err != nil {
		m.t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !m.peers.got(frame) {
		if time.Now().After(deadline) {
			m.t.Fatalf("the agent did not take %q", frame)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (m *move) quiet() {
	m.t.Helper()
	if n := m.disconnected.Load(); n != 0 {
		m.t.Fatalf("the agent reported %d disconnects", n)
	}
	if n := m.peers.detached.Load(); n != 0 {
		m.t.Fatalf("the agent's channels were dropped %d times", n)
	}
}

func ended(t *testing.T, h *hubtest.Host, within time.Duration) {
	t.Helper()
	select {
	case <-h.Done():
	case <-time.After(within):
		t.Fatalf("the agent kept a socket open for more than %s", within)
	}
}

// Asked to move, the agent opens a second socket and keeps the first. When the relay starts
// using the second it becomes the one the agent works on; the first is let go when the relay
// closes it, without a disconnect, a backoff or a third connection.
func TestRelocateMovesToTheSecondSocketWhenTheRelayUsesIt(t *testing.T) {
	m := newMove(t)
	m.handled(m.first, "before")
	m.relocate(m.first)
	second := m.next(5 * time.Second)
	// Until the relay uses the second socket, the first is still the one.
	m.handled(m.first, "still the first")
	if n := m.peers.attached.Load(); n != 1 {
		t.Fatalf("channels attached %d times before the move", n)
	}
	m.handled(second, "on the second")
	if n := m.peers.attached.Load(); n != 2 {
		t.Fatalf("channels attached %d times after the move", n)
	}
	// What still arrives on the first socket belongs to channels that have ended.
	if err := m.first.SendBinary([]byte("late on the first")); err != nil {
		t.Fatal(err)
	}
	if err := m.first.Close(4410, "a newer connection of this device has taken over"); err != nil {
		t.Fatal(err)
	}
	m.none(400 * time.Millisecond)
	m.handled(second, "after the first closed")
	if m.peers.got("late on the first") {
		t.Fatal("a frame on the socket that was moved away from was taken")
	}
	m.quiet()
}

// With no client to make the relay use the second socket, the relay closing the first is what
// moves the agent over.
func TestRelocateMovesWhenTheFirstSocketCloses(t *testing.T) {
	m := newMove(t)
	m.relocate(m.first)
	second := m.next(5 * time.Second)
	if err := m.first.Close(4410, "a newer connection of this device has taken over"); err != nil {
		t.Fatal(err)
	}
	m.handled(second, "on the second")
	m.none(400 * time.Millisecond)
	if n := m.peers.attached.Load(); n != 2 {
		t.Fatalf("channels attached %d times", n)
	}
	m.quiet()
}

// While nothing else will take the agent (every other process answers 503), it keeps the
// socket it has. When that is closed at the end of the relay's time, it reconnects the usual
// way and says so.
func TestRelocateKeepsTheFirstSocketWhenNoOtherWillTakeIt(t *testing.T) {
	m := newMove(t)
	m.hub.Refuse.Store(1000)
	m.relocate(m.first)
	time.Sleep(1500 * time.Millisecond)
	m.handled(m.first, "still served")
	m.quiet()
	m.hub.Refuse.Store(0)
	if err := m.first.Close(4411, "this server is restarting"); err != nil {
		t.Fatal(err)
	}
	next := m.next(5 * time.Second)
	m.handled(next, "after reconnecting")
	if n := m.disconnected.Load(); n != 1 {
		t.Fatalf("the agent reported %d disconnects", n)
	}
}

// A second socket that ends before it has taken over is replaced by another, and the first is
// kept meanwhile.
func TestRelocateTriesAgainWhenTheSecondSocketEnds(t *testing.T) {
	m := newMove(t)
	m.relocate(m.first)
	second := m.next(5 * time.Second)
	second.Drop()
	third := m.next(5 * time.Second)
	m.handled(m.first, "still the first")
	m.handled(third, "on the third")
	m.quiet()
}

// The first socket closes while the second cannot be opened: the agent is not left waiting on
// a socket that will never come. It reconnects.
func TestRelocateRecoversWhenTheFirstClosesAndThereIsNoSecond(t *testing.T) {
	m := newMove(t)
	m.hub.Refuse.Store(1000)
	m.relocate(m.first)
	time.Sleep(700 * time.Millisecond)
	if err := m.first.Close(4411, "this server is restarting"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	m.hub.Refuse.Store(0)
	next := m.next(5 * time.Second)
	m.handled(next, "after reconnecting")
}

// A second socket that takes over and then ends at once must not leave the agent waiting on
// the first, which the relay may never close: it lets the first go and reconnects promptly.
func TestRelocateRecoversWhenTheSecondSocketEndsAfterTakingOver(t *testing.T) {
	m := newMove(t)
	m.relocate(m.first)
	second := m.next(5 * time.Second)
	m.handled(second, "on the second")
	second.Drop()
	ended(t, m.first, 3*time.Second)
	next := m.next(3 * time.Second)
	m.handled(next, "after reconnecting")
}

// Two restarts one after the other: asked to move again on the socket it has just moved to,
// while the first is still open, the agent moves again.
func TestRelocateAgainStraightAfterAMove(t *testing.T) {
	m := newMove(t)
	m.relocate(m.first)
	second := m.next(5 * time.Second)
	m.handled(second, "on the second")
	m.relocate(second)
	third := m.next(5 * time.Second)
	m.handled(third, "on the third")
	_ = m.first.Close(4410, "moved")
	_ = second.Close(4410, "moved")
	m.none(400 * time.Millisecond)
	m.handled(third, "after both closed")
	m.quiet()
}
