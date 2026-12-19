package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// stalledClient opens owner's client socket at the process, dials device on channel 1 and then
// reads nothing more: whatever its machine sends waits in the relay.
func (c *cluster) stalledClient(owner, device string) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, muxURL(c.h[0].srv.URL, c.h[0].ticket("web:"+owner)), nil)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { ws.CloseNow() })
	if _, _, err := ws.Read(ctx); err != nil { // relay.hello
		c.t.Fatal(err)
	}
	for _, f := range [][]byte{sc.Frame(1, sc.KindDial, []byte(`{"host":"`+device+`"}`)), sc.Frame(1, sc.KindOpen, []byte(`{}`))} {
		if err := ws.Write(ctx, websocket.MessageBinary, f); err != nil {
			c.t.Fatal(err)
		}
	}
}

// flood has the machine send n frames of size bytes on ch, as fast as the relay takes them,
// and reports the most its account had waiting at the process meanwhile.
func flood(c *cluster, m *machine, owner string, ch uint32, n, size int) int64 {
	big := make([]byte, size)
	var most int64
	for range n {
		m.sendFrame(ch, sc.KindTransport, big)
		most = max(most, c.s[0].queues().held(owner))
	}
	// Let the relay's read loop catch up with the last frames.
	time.Sleep(100 * time.Millisecond)
	return max(most, c.s[0].queues().held(owner))
}

// memoryOf is a memory reading for the process in which its queues are all that is in use,
// against a limit at which shedding starts with 17 MiB waiting.
func memoryOf(s *Server) memoryUse {
	return memoryUse{used: uint64(s.queues().total()), limit: 20 << 20, source: "test"}
}

// One account whose client reads slowly fills only its own budget. Without the budget its
// machine's frames pile up until the process is near its memory limit and refuses every
// account's new sockets; with it, the account's channel is closed for falling behind, the
// process never gets there, and another account opens a socket and is served as usual.
func TestOneAccountAtItsQueueLimitDoesNotShutOutAnother(t *testing.T) {
	for _, budget := range []int64{-1, 8 << 20} {
		name := "no budget"
		if budget > 0 {
			name = "budget"
		}
		t.Run(name, func(t *testing.T) {
			c := newCluster(t, 1)
			s := c.s[0]
			s.AccountQueueBytes, s.MemoryShed = budget, 0.85
			c.enrol("alice", "a1")
			c.enrol("bob", "b1")
			a1 := c.machine(0, "alice", "a1", newKey(t))
			b1 := c.machine(0, "bob", "b1", newKey(t))
			c.stalledClient("alice", "a1")
			ch, k, _ := a1.frame(t)
			if k != sc.KindOpen {
				t.Fatalf("alice's machine got kind %d first", k)
			}
			// 48 MiB, far more than the socket's buffers take.
			most := flood(c, a1, "alice", ch, 96, 512<<10)
			s.sampleMemory(memoryOf(s))
			m, code := openMux(t, c.h[0].srv.URL, c.h[0].ticket("web:bob"), nil)
			if budget < 0 {
				// The issue as it was: alice's queue alone puts the process over the line.
				if !s.shedding.Load() || m != nil || code != http.StatusServiceUnavailable {
					t.Fatalf("with no budget: %d MiB waiting, shedding %v, bob's socket %d", most>>20, s.shedding.Load(), code)
				}
				return
			}
			if most > budget+frameLimit {
				t.Fatalf("alice had %d bytes waiting; her budget is %d", most, budget)
			}
			if s.shedding.Load() || m == nil {
				t.Fatalf("bob was shut out: shedding %v, socket %d", s.shedding.Load(), code)
			}
			if s.queues().closed.Load() == 0 {
				t.Fatal("alice's channel was not closed for going over her budget")
			}
			// Alice's machine is told its client has gone.
			waitFor(t, "alice's machine to hear its client has gone", func() bool {
				select {
				case f := <-a1.frames:
					_, k, p, _ := sc.SplitFrame(f)
					return k == sc.KindClose && string(p) == "client_gone"
				default:
					return false
				}
			})
			// And bob is served.
			m.dial(1, "b1")
			m.send(1, sc.KindOpen, `{}`)
			bch, k, _ := b1.frame(t)
			if k != sc.KindOpen {
				t.Fatalf("bob's machine got kind %d", k)
			}
			b1.sendFrame(bch, sc.KindTransport, []byte("hello bob"))
			m.want(1, sc.KindTransport, "hello bob")
		})
	}
}

// Near the memory limit the account holding the most is cut back first: several accounts each
// under their budget can still fill a process together, and then the heaviest loses its
// channels, the process takes new sockets again, and the others are untouched.
func TestNearTheMemoryLimitTheHeaviestAccountIsCutBack(t *testing.T) {
	c := newCluster(t, 1)
	s := c.s[0]
	s.MemoryShed = 0.85
	c.enrol("alice", "a1")
	c.enrol("carol", "c1")
	c.enrol("bob", "b1")
	a1 := c.machine(0, "alice", "a1", newKey(t))
	c1 := c.machine(0, "carol", "c1", newKey(t))
	b1 := c.machine(0, "bob", "b1", newKey(t))
	c.stalledClient("alice", "a1")
	c.stalledClient("carol", "c1")
	ach, _, _ := a1.frame(t)
	cch, _, _ := c1.frame(t)
	flood(c, a1, "alice", ach, 64, 512<<10)
	flood(c, c1, "carol", cch, 8, 512<<10)
	// Bob is already connected and talking to his machine.
	bob := c.mux(0, 0, "bob")
	bob.dial(1, "b1")
	bob.send(1, sc.KindOpen, `{}`)
	bch, _, _ := b1.frame(t)
	carolHeld := s.queues().held("carol")
	s.sampleMemory(memoryOf(s))
	if !s.shedding.Load() {
		t.Fatalf("not near the limit with %d MiB waiting", s.queues().total()>>20)
	}
	if got := s.queues().held("alice"); got >= shedEvictFloor {
		t.Fatalf("alice, the heaviest, still has %d MiB waiting", got>>20)
	}
	if got := s.queues().held("carol"); got != carolHeld {
		t.Fatalf("carol, under the floor, was cut from %d to %d", carolHeld, got)
	}
	s.sampleMemory(memoryOf(s))
	if s.shedding.Load() {
		t.Fatalf("still refusing with %d MiB waiting", s.queues().total()>>20)
	}
	if m, code := openMux(t, c.h[0].srv.URL, c.h[0].ticket("web:bob"), nil); m == nil {
		t.Fatalf("a new socket for bob: %d", code)
	}
	b1.sendFrame(bch, sc.KindTransport, []byte("still here"))
	bob.want(1, sc.KindTransport, "still here")
}

// The budget is per account: what one account has waiting leaves another's room alone, a
// queue that closes gives its bytes back, and one frame always fits an account with nothing
// waiting.
func TestAccountQueuesAreCountedPerAccount(t *testing.T) {
	q := (&Server{AccountQueueBytes: 100}).queues()
	a1, a2 := q.hold("alice", func() {}), q.hold("alice", func() {})
	b := q.hold("bob", func() {})
	if ok, _ := a1.take(60); !ok {
		t.Fatal("alice's first 60 bytes")
	}
	if ok, _ := a2.take(60); ok {
		t.Fatal("alice went over her budget on her second queue")
	}
	if ok, _ := b.take(100); !ok {
		t.Fatal("bob was refused for alice's bytes")
	}
	a1.give(30)
	if ok, _ := a2.take(60); !ok {
		t.Fatal("bytes given back were not reusable")
	}
	a1.end()
	a1.end()
	if got := q.held("alice"); got != 60 {
		t.Fatalf("alice holds %d after one queue closed, want 60", got)
	}
	if ok, ended := a1.take(1); ok || !ended {
		t.Fatal("a closed queue took bytes")
	}
	a2.end()
	b.end()
	if len(q.accounts) != 0 || q.total() != 0 {
		t.Fatalf("closed queues left %d accounts, %d bytes", len(q.accounts), q.total())
	}
	big := q.hold("alice", func() {})
	if ok, _ := big.take(1000); !ok {
		t.Fatal("an account with nothing waiting refused one frame")
	}
	// No limit.
	none := (&Server{AccountQueueBytes: -1}).queues().hold("alice", func() {})
	if ok, _ := none.take(1 << 40); !ok {
		t.Fatal("refused with no limit")
	}
	var nilHold *queueHold
	if ok, ended := nilHold.take(1); !ok || ended {
		t.Fatal("a nil hold refused")
	}
}

// The heaviest account loses its largest queues first, only as many as bring it under the
// floor, and an account under the floor is never cut.
func TestEvictionTakesTheLargestQueuesOfTheHeaviestAccount(t *testing.T) {
	q := (&Server{AccountQueueBytes: -1}).queues()
	var evicted []string
	// Evicting a queue closes its channel, which ends the queue.
	hold := func(owner, name string, n int) {
		var h *queueHold
		h = q.hold(owner, func() {
			evicted = append(evicted, name)
			h.end()
		})
		h.take(n)
	}
	hold("alice", "a-small", 1<<20)
	hold("alice", "a-big", 10<<20)
	hold("alice", "a-mid", 4<<20)
	hold("carol", "c", 7<<20)
	if held := q.evictHeaviest(8 << 20); held != 15<<20 {
		t.Fatalf("cut an account holding %d", held)
	}
	if len(evicted) != 1 || evicted[0] != "a-big" {
		t.Fatalf("evicted %v, want only alice's largest", evicted)
	}
	evicted = nil
	if held := q.evictHeaviest(8 << 20); held != 0 || len(evicted) != 0 {
		t.Fatalf("with every account under the floor, cut %d: %v", held, evicted)
	}
}

// countedRoutes is a store that counts its lookups.
type countedRoutes struct {
	*MemoryStore
	lookups atomic.Int32
}

func (s *countedRoutes) Route(ctx context.Context, id string) (*Route, error) {
	s.lookups.Add(1)
	return s.MemoryStore.Route(ctx, id)
}

// Dials to machines that are not the account's cost a lookup each, so they are metered per
// account (issue #514): past the limit they wait instead of being looked up, while another
// account's dials, and the same account's once its meter refills, are looked up as usual.
func TestRefusedDialsAreMeteredPerAccount(t *testing.T) {
	store := &countedRoutes{MemoryStore: &MemoryStore{}}
	s := &Server{Auth: tokenAuth{}, Devices: store, RefusedDials: 5}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	r := &dirRig{t, s, store.MemoryStore, h}
	r.enrol("bob", "b1")
	startRelayHost(t, r, "bob", "b1")
	mallory, _ := openMux(t, srv.URL, h.ticket("web:mallory"), nil)
	const dials = 40
	for ch := uint32(1); ch <= dials; ch++ {
		mallory.dial(ch, "b1")
	}
	// Served side by side, so in any order.
	for range 5 {
		if _, k, p := mallory.frame(); k != sc.KindClose || p != sc.ReasonHostOffline {
			t.Fatalf("a dial within the meter: kind %d %q", k, p)
		}
	}
	mallory.quiet(100 * time.Millisecond)
	if got := store.lookups.Load(); got != 5 {
		t.Fatalf("%d dials to another account's machine started %d lookups; the meter allows 5", dials, got)
	}
	// Bob is not held back by mallory's dials.
	bob, _ := openMux(t, srv.URL, h.ticket("web:bob"), nil)
	bob.dial(1, "b1")
	bob.send(1, sc.KindOpen, `{}`)
	bob.dial(2, "nobody")
	bob.want(2, sc.KindClose, sc.ReasonHostOffline)
}

// The meter refills with time, a lookup that finds the account's own machine gives its token
// back, and a waiting dial gives up with its context.
func TestTheDialMeter(t *testing.T) {
	now := time.Unix(0, 0)
	d := &dialLimits{per: 2, buckets: map[string]*dialBucket{}, now: func() time.Time { return now }}
	ctx := context.Background()
	for range 2 {
		if d.take(ctx, "alice") != nil {
			t.Fatal("refused within the burst")
		}
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if d.take(short, "alice") == nil {
		t.Fatal("took a third token at once")
	}
	if d.waited.Load() != 1 {
		t.Fatalf("waited %d", d.waited.Load())
	}
	if d.take(ctx, "bob") != nil {
		t.Fatal("bob was held back by alice")
	}
	d.give("alice")
	if d.take(ctx, "alice") != nil {
		t.Fatal("a token given back was not reusable")
	}
	now = now.Add(30 * time.Second) // one token at two a minute
	if d.take(ctx, "alice") != nil {
		t.Fatal("the meter did not refill")
	}
	off := &dialLimits{per: -1}
	for range 100 {
		if off.take(ctx, "alice") != nil {
			t.Fatal("refused with no limit")
		}
	}
}
