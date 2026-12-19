package server

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// evicted is a queue's evict for tests: it says on a channel that it ran.
func evicted() (func(), <-chan struct{}) {
	ran := make(chan struct{}, 8)
	return func() { ran <- struct{}{} }, ran
}

func ranSoon(t *testing.T, what string, ran <-chan struct{}) {
	t.Helper()
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s was not closed", what)
	}
}

func notRun(t *testing.T, what string, ran <-chan struct{}) {
	t.Helper()
	select {
	case <-ran:
		t.Fatalf("%s was closed", what)
	case <-time.After(50 * time.Millisecond):
	}
}

// What a queue holds is counted against its account and the process until it is let go, and
// a queue that has ended counts nothing more.
func TestHeldBytesAreCountedUntilLetGo(t *testing.T) {
	s := &Server{HeldProcess: -1}
	a := s.heldOpen("alice", heldClient, nil)
	b := s.heldOpen("alice", heldLink, nil)
	c := s.heldOpen("bob", heldMachine, nil)
	if !a.add(5) || !b.add(3) || !c.add(2) {
		t.Fatal("a frame under every limit was refused")
	}
	if got := s.held.total.Load(); got != 10 {
		t.Fatalf("the process holds %d, want 10", got)
	}
	if got := a.owner.bytes.Load(); got != 8 {
		t.Fatalf("alice holds %d, want 8", got)
	}
	if got := [heldKinds]int64{s.held.kinds[0].Load(), s.held.kinds[1].Load(), s.held.kinds[2].Load()}; got != [heldKinds]int64{5, 2, 3} {
		t.Fatalf("by queue: %v", got)
	}
	a.sub(2)
	// More than it holds: a frame is never let go twice, but if it were the count would not
	// go below zero.
	c.sub(9)
	if got := s.held.total.Load(); got != 6 {
		t.Fatalf("after letting go: %d, want 6", got)
	}
	b.end()
	b.end()
	if b.add(1) {
		t.Fatal("a queue that ended took a frame")
	}
	b.sub(3)
	a.end()
	c.end()
	if got := s.held.total.Load(); got != 0 {
		t.Fatalf("with every queue ended the process holds %d", got)
	}
	if len(s.held.owners) != 0 {
		t.Fatalf("accounts with nothing open are still kept: %d", len(s.held.owners))
	}
	if process, account := s.heldPeaks(); process != 10 || account != 8 {
		t.Fatalf("the peaks were %d and %d, want 10 and 8", process, account)
	}
	if process, account := s.heldPeaks(); process != 0 || account != 0 {
		t.Fatalf("the peaks were not started again: %d and %d", process, account)
	}
	// A queue nobody counts holds anything.
	var none *heldQueue
	if !none.add(1 << 40) {
		t.Fatal("a queue with no count refused a frame")
	}
	none.sub(1)
	none.end()
}

// Past the account's limit its heaviest queue is closed, whichever queue the frame was for,
// and what that queue held is let go at once. Another account is not touched.
func TestAnAccountPastItsLimitLosesItsHeaviestQueue(t *testing.T) {
	s := &Server{HeldAccount: 10, HeldProcess: -1}
	closeBig, bigClosed := evicted()
	closeSmall, smallClosed := evicted()
	closeBob, bobClosed := evicted()
	big := s.heldOpen("alice", heldClient, closeBig)
	small := s.heldOpen("alice", heldMachine, closeSmall)
	bob := s.heldOpen("bob", heldClient, closeBob)
	if !big.add(7) || !bob.add(10) || !small.add(3) {
		t.Fatal("a frame that reached the limit, and did not pass it, was refused")
	}
	if !small.add(1) {
		t.Fatal("the queue that was not closed lost its frame")
	}
	ranSoon(t, "alice's heaviest queue", bigClosed)
	notRun(t, "alice's lighter queue", smallClosed)
	notRun(t, "another account's queue", bobClosed)
	if got := small.owner.bytes.Load(); got != 4 {
		t.Fatalf("alice holds %d after the close, want 4", got)
	}
	if big.add(1) {
		t.Fatal("the closed queue took another frame")
	}
	// The frame that passes the limit is refused when its own queue is the heaviest.
	if small.add(7) {
		t.Fatal("the queue that was closed kept its frame")
	}
	ranSoon(t, "alice's remaining queue", smallClosed)
	if got := s.held.total.Load(); got != 10 {
		t.Fatalf("the process holds %d, want bob's 10", got)
	}
	if closed, logged := s.held.closed[heldOverAccount].Load(), s.held.logged[heldOverAccount].Load(); closed != 2 || logged != 0 {
		t.Fatalf("counted %d closed and %d logged, want 2 and 0", closed, logged)
	}
}

// Past the process's limit the heaviest account's heaviest queue is closed: not the queue of
// whoever sent the frame that passed it.
func TestTheProcessPastItsLimitClosesTheHeaviestAccountsQueue(t *testing.T) {
	s := &Server{HeldAccount: -1, HeldProcess: 10}
	closeBig, bigClosed := evicted()
	closeSmall, smallClosed := evicted()
	closeBob, bobClosed := evicted()
	big := s.heldOpen("alice", heldClient, closeBig)
	small := s.heldOpen("alice", heldClient, closeSmall)
	bob := s.heldOpen("bob", heldClient, closeBob)
	big.add(5)
	small.add(2)
	bob.add(3)
	if !bob.add(1) {
		t.Fatal("the lighter account lost the frame that passed the process's limit")
	}
	ranSoon(t, "the heaviest account's heaviest queue", bigClosed)
	notRun(t, "its lighter queue", smallClosed)
	notRun(t, "the lighter account's queue", bobClosed)
	if got := s.held.total.Load(); got != 6 {
		t.Fatalf("the process holds %d after the close, want 6", got)
	}
	if got := s.held.closed[heldOverProcess].Load(); got != 1 {
		t.Fatalf("counted %d closed for the process's limit", got)
	}
}

// With Server.HeldLogOnly nothing is closed: each time a limit is passed is counted once,
// until what is held has fallen well back under it, and logged.
func TestLimitsCanOnlyLog(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	s := &Server{HeldLogOnly: true, HeldAccount: 10, HeldProcess: 20, Logf: func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	closeIt, closed := evicted()
	alice := s.heldOpen("alice", heldClient, closeIt)
	bob := s.heldOpen("bob", heldClient, closeIt)
	for range 12 {
		if !alice.add(1) {
			t.Fatal("a frame was refused with the limits only logging")
		}
	}
	if got := s.held.logged[heldOverAccount].Load(); got != 1 {
		t.Fatalf("one time past the account's limit was counted %d times", got)
	}
	for range 9 {
		bob.add(1)
	}
	if got := s.held.logged[heldOverProcess].Load(); got != 1 {
		t.Fatalf("one time past the process's limit was counted %d times", got)
	}
	// Back under, and past again: counted again.
	alice.sub(8)
	alice.add(7)
	if got := s.held.logged[heldOverAccount].Load(); got != 2 {
		t.Fatalf("a second time past the account's limit: counted %d", got)
	}
	notRun(t, "a queue", closed)
	if got := s.held.closed[heldOverAccount].Load() + s.held.closed[heldOverProcess].Load(); got != 0 {
		t.Fatalf("%d queues were counted as closed", got)
	}
	mu.Lock()
	defer mu.Unlock()
	all := strings.Join(lines, "\n")
	for _, want := range []string{"more is only logged", "past the limit for the account", "past the limit for the process", "would be closed"} {
		if !strings.Contains(all, want) {
			t.Errorf("the log does not say %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "alice") || strings.Contains(all, "bob") {
		t.Errorf("the log names an account:\n%s", all)
	}
}

// The account's limit has a default; the process's comes from the memory limit, and there is
// none without one. A setting below zero turns either off.
func TestHeldLimitsDefault(t *testing.T) {
	limit := float64(512 << 20)
	limited := func() (memoryUse, error) { return memoryUse{limit: uint64(limit)}, nil }
	unlimited := func() (memoryUse, error) { return memoryUse{}, errNoMemoryLimit }
	for _, tc := range []struct {
		name             string
		s                *Server
		account, process int64
	}{
		{"defaults", &Server{readMemory: limited}, DefaultHeldAccount, int64(limit * heldProcessShare)},
		{"no memory limit", &Server{readMemory: unlimited}, DefaultHeldAccount, 0},
		{"set", &Server{readMemory: limited, HeldAccount: 1 << 20, HeldProcess: 2 << 20}, 1 << 20, 2 << 20},
		{"off", &Server{readMemory: limited, HeldAccount: -1, HeldProcess: -1}, 0, 0},
	} {
		tc.s.heldOpen("alice", heldClient, nil).end()
		if account, process := tc.s.heldLimits(); account != tc.account || process != tc.process {
			t.Errorf("%s: %d for an account and %d for the process, want %d and %d", tc.name, account, process, tc.account, tc.process)
		}
	}
	if DefaultHeldAccount < clientQueueBytes {
		t.Error("the default would close an account's only channel before the channel's own bound")
	}
}

// Queues that fill, drain, end and are closed for a limit all at once leave nothing counted.
func TestHeldCountSurvivesEverythingAtOnce(t *testing.T) {
	s := &Server{HeldAccount: 4096, HeldProcess: 16384, readMemory: func() (memoryUse, error) { return memoryUse{}, errors.New("unused") }}
	var wg sync.WaitGroup
	for w := range 16 {
		wg.Go(func() {
			owner := fmt.Sprint("account", w%5)
			for range 200 {
				var q *heldQueue
				q = s.heldOpen(owner, heldKind(w%int(heldKinds)), func() { q.sub(64) })
				for i := range 40 {
					if q.add(256) && i%3 == 0 {
						q.sub(256)
					}
				}
				q.end()
			}
		})
	}
	wg.Wait()
	if got := s.held.total.Load(); got != 0 {
		t.Fatalf("with every queue ended the process holds %d", got)
	}
	for i := range s.held.kinds {
		if got := s.held.kinds[i].Load(); got != 0 {
			t.Fatalf("%s queues hold %d", heldKindNames[i], got)
		}
	}
	s.held.mu.Lock()
	defer s.held.mu.Unlock()
	if len(s.held.owners) != 0 {
		t.Fatalf("%d accounts are still kept", len(s.held.owners))
	}
}

// heldFrame is a frame's payload for the tests below, and heldFrameBytes what the relay
// counts for it: the payload and its kind.
var heldFrame = strings.Repeat("x", 60<<10)

const heldFrameBytes = 60<<10 + 1

// stallClient stops every channel of the account's client sockets at a process from being
// written to, as a client that takes nothing does. What it returns lets them go.
func stallClient(s *Server) (release func()) {
	s.mu.Lock()
	var chans []*muxChan
	for m := range s.muxes {
		m.mu.Lock()
		for _, c := range m.chans {
			chans = append(chans, c)
		}
		m.mu.Unlock()
	}
	s.mu.Unlock()
	for _, c := range chans {
		c.wmu.Lock()
	}
	return sync.OnceFunc(func() {
		for _, c := range chans {
			c.wmu.Unlock()
		}
	})
}

// A client that takes nothing on several channels holds no more than its account may: the
// heaviest channel is closed for falling behind and what waited for it is dropped, not
// written. The other channels lose nothing.
func TestSlowChannelsOfOneAccountHoldOnlySoMuch(t *testing.T) {
	c := newCluster(t, 1)
	s := c.s[0]
	s.HeldAccount, s.HeldProcess = 512<<10, -1
	c.enrol("alice", "box")
	box := c.machine(0, "alice", "box", newKey(t))
	m := c.mux(0, 0, "alice")
	var at [3]uint32
	for i := range at {
		m.dial(uint32(i+1), "box")
		m.send(uint32(i+1), sc.KindOpen, `{}`)
		at[i], _, _ = box.frame(t)
	}
	release := stallClient(s)
	defer release()
	// Five frames for the first channel and two for each of the others: the ninth is past
	// the limit.
	for i, n := range [3]int{5, 2, 2} {
		for range n {
			box.sendFrame(at[i], sc.KindTransport, []byte(heldFrame))
		}
	}
	waitFor(t, "the heaviest channel to be closed", func() bool { return s.held.closed[heldOverAccount].Load() == 1 })
	waitFor(t, "what it held to be let go", func() bool { return s.held.total.Load() == 4*heldFrameBytes })
	if got := s.held.kinds[heldClient].Load(); got != 4*heldFrameBytes {
		t.Fatalf("the queues for clients hold %d", got)
	}
	release()
	got := map[uint32]int{}
	closed := false
	for !closed || got[2] < 2 || got[3] < 2 {
		ch, kind, payload := m.frame()
		switch {
		case kind == sc.KindTransport:
			got[ch]++
		case ch == 1 && kind == sc.KindClose && payload == sc.ReasonBackpressure:
			closed = true
		default:
			t.Fatalf("channel %d got kind %d %q", ch, kind, payload)
		}
	}
	// The frame being written when the channel was closed may have gone out; nothing queued did.
	if got[1] > 1 || got[2] != 2 || got[3] != 2 {
		t.Fatalf("frames taken by channel: %v", got)
	}
	if ch, kind, payload := box.frame(t); ch != at[0] || kind != sc.KindClose || string(payload) != "client_gone" {
		t.Fatalf("the machine was told %d %d %q", ch, kind, payload)
	}
	m.quiet(100 * time.Millisecond)
	waitFor(t, "nothing to be held", func() bool { return s.held.total.Load() == 0 })
}

// What clients queue for a machine that takes nothing is counted the same way, across
// channels, and the heaviest channel is the one the client loses.
func TestChannelsToASlowMachineHoldOnlySoMuch(t *testing.T) {
	c := newCluster(t, 1)
	s := c.s[0]
	s.HeldAccount, s.HeldProcess = 512<<10, -1
	c.enrol("alice", "slow")
	slow := c.machine(0, "alice", "slow", newKey(t))
	m := c.mux(0, 0, "alice")
	var at [3]uint32
	for i := range at {
		m.dial(uint32(i+1), "slow")
		m.send(uint32(i+1), sc.KindOpen, `{}`)
		at[i], _, _ = slow.frame(t)
	}
	stalled := c.conn(0, "slow")
	stalled.wmu.Lock()
	release := sync.OnceFunc(stalled.wmu.Unlock)
	defer release()
	for i, n := range [3]int{5, 2, 2} {
		for range n {
			m.send(uint32(i+1), sc.KindTransport, heldFrame)
		}
	}
	m.want(1, sc.KindClose, sc.ReasonBackpressure)
	if got := s.held.closed[heldOverAccount].Load(); got != 1 {
		t.Fatalf("%d channels were closed", got)
	}
	waitFor(t, "what it held to be let go", func() bool { return s.held.total.Load() == 4*heldFrameBytes })
	release()
	// The machine takes what the other two channels queued, and the closed channel's end. The
	// frame being written when it was closed may arrive; nothing queued behind it does.
	got := map[uint32]int{}
	ended := false
	for !ended || got[at[1]] < 2 || got[at[2]] < 2 {
		ch, kind, payload := slow.frame(t)
		switch {
		case kind == sc.KindTransport:
			got[ch]++
		case ch == at[0] && kind == sc.KindClose && string(payload) == "client_gone":
			ended = true
		default:
			t.Fatalf("the machine got %d %d %q", ch, kind, payload)
		}
	}
	if got[at[0]] > 1 || got[at[1]] != 2 || got[at[2]] != 2 {
		t.Fatalf("frames taken by channel: %v", got)
	}
	m.quiet(100 * time.Millisecond)
	waitFor(t, "nothing to be held", func() bool { return s.held.total.Load() == 0 })
}

// With the limits only logging, the same account loses nothing: every frame arrives, and the
// time it passed its limit is counted.
func TestHeldLimitsCloseNothingWhenOnlyLogging(t *testing.T) {
	c := newCluster(t, 1)
	s := c.s[0]
	s.HeldLogOnly, s.HeldAccount, s.HeldProcess = true, 512<<10, -1
	c.enrol("alice", "slow")
	slow := c.machine(0, "alice", "slow", newKey(t))
	m := c.mux(0, 0, "alice")
	for ch := uint32(1); ch <= 3; ch++ {
		m.dial(ch, "slow")
		m.send(ch, sc.KindOpen, `{}`)
		slow.frame(t)
	}
	stalled := c.conn(0, "slow")
	stalled.wmu.Lock()
	release := sync.OnceFunc(stalled.wmu.Unlock)
	defer release()
	for i, n := range [3]int{5, 2, 2} {
		for range n {
			m.send(uint32(i+1), sc.KindTransport, heldFrame)
		}
	}
	waitFor(t, "the limit to be counted as passed", func() bool { return s.held.logged[heldOverAccount].Load() == 1 })
	waitFor(t, "every frame to be held", func() bool { return s.held.total.Load() == 9*heldFrameBytes })
	m.quiet(100 * time.Millisecond)
	release()
	for range 9 {
		if _, kind, _ := slow.frame(t); kind != sc.KindTransport {
			t.Fatalf("the machine got kind %d", kind)
		}
	}
	if got := s.held.closed[heldOverAccount].Load(); got != 0 {
		t.Fatalf("%d channels were closed", got)
	}
	waitFor(t, "nothing to be held", func() bool { return s.held.total.Load() == 0 })
}

// What one machine queues for another that takes nothing is counted too, and the heaviest
// machine-to-machine channel is closed at both ends.
func TestLinksToASlowMachineHoldOnlySoMuch(t *testing.T) {
	r := siblingRig(t, true)
	// These machines read frames of at most 32 KiB: nine of 16 KiB pass a limit of 140.
	r.s.HeldAccount, r.s.HeldProcess = 140<<10, -1
	frame := make([]byte, 16<<10)
	const frameBytes = 16<<10 + 1
	r.enrol("alice", "box1", "box2")
	a := startRelayHost(t, r, "alice", "box1")
	b := startRelayHost(t, r, "alice", "box2")
	a.dial(dialCh, "box2")
	heavy, _, _ := b.frame(t)
	a.dial(dialCh+1, "box2")
	light, _, _ := b.frame(t)
	stalled := r.conn("box2")
	stalled.wmu.Lock()
	release := sync.OnceFunc(stalled.wmu.Unlock)
	defer release()
	for range 5 {
		a.sendFrame(dialCh, sc.KindTransport, frame)
	}
	for range 4 {
		a.sendFrame(dialCh+1, sc.KindTransport, frame)
	}
	if ch, kind, payload := a.frame(t); ch != dialCh || kind != sc.KindClose || string(payload) != sc.ReasonBackpressure {
		t.Fatalf("the calling machine was told %d %d %q", ch, kind, payload)
	}
	if got := r.s.held.kinds[heldLink].Load(); got != 4*frameBytes {
		t.Fatalf("the links hold %d after the close", got)
	}
	release()
	got := map[uint32]int{}
	closed := false
	for !closed || got[light] < 4 {
		ch, kind, payload := b.frame(t)
		switch {
		case kind == sc.KindTransport:
			got[ch]++
		case ch == heavy && kind == sc.KindClose && string(payload) == sc.ReasonBackpressure:
			closed = true
		default:
			t.Fatalf("the slow machine got %d %d %q", ch, kind, payload)
		}
	}
	if got[heavy] > 1 || got[light] != 4 {
		t.Fatalf("frames taken by channel: %v", got)
	}
	waitFor(t, "nothing to be held", func() bool { return r.s.held.total.Load() == 0 })
}
