package server

import (
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// The relay holds a frame from the moment one side sent it until the other side has taken it:
// in a client channel's queue for a slow client, in a client socket's queue for a slow machine,
// and in a machine-to-machine channel's queue for a slow far end. Each queue has its own bound,
// but one account can open many of them, and together they could fill the process until it
// refused everyone's new sockets (issue #511). So every held byte is also counted here against
// the account it is held for and against the process, and each has a limit. Past a limit the
// heaviest queue is closed as one that fell behind (sc.ReasonBackpressure) and what it held is
// dropped at once.

const (
	// DefaultHeldAccount is how much the relay holds for one account at one process, unless
	// Server.HeldAccount says otherwise: as much as one channel may hold (clientQueueBytes).
	// A machine's agent sends at most wire.StreamWindow (1 MiB) of a stream past what the
	// client acknowledged, so an account that is only slow holds far less.
	DefaultHeldAccount = 64 << 20
	// heldProcessShare is the share of the memory limit the queues of every account may hold
	// together, unless Server.HeldProcess says otherwise: well under where new sockets are
	// refused (DefaultMemoryShed), with room for everything else the process keeps.
	heldProcessShare = 0.4
	// heldLogEvery is how often one limit is logged about at most. Every time is counted.
	heldLogEvery = 10 * time.Second
	// heldRounds bounds how many queues one frame can close: it takes one, unless several
	// frames passed a limit together.
	heldRounds = 8
)

// heldKind is whose queue it is: frames waiting for a client, for a machine from a client, or
// for the far end of a machine-to-machine channel.
type heldKind int

const (
	heldClient heldKind = iota
	heldMachine
	heldLink
	heldKinds
)

var heldKindNames = [heldKinds]string{"client", "machine", "link"}

// The limits a queue can be closed for.
const (
	heldOverAccount = iota
	heldOverProcess
	heldLimits
)

var heldLimitNames = [heldLimits]string{"account", "process"}

// heldBook is what this process holds, by account.
type heldBook struct {
	total atomic.Int64
	kinds [heldKinds]atomic.Int64
	// peakTotal and peakAccount are the most held at once, by the process and by any one
	// account, since they were last read (heldPeaks).
	peakTotal, peakAccount atomic.Int64
	// closed are the queues closed for a limit, and logged the times a limit was passed
	// while limits only log (Server.HeldLogOnly).
	closed, logged [heldLimits]atomic.Int64
	// overProcess is set, while limits only log, from the frame that passed the process's
	// limit until the process holds well under it again: one count for one excursion.
	overProcess atomic.Bool

	once sync.Once
	// derived is the process's limit worked out from the memory limit (once).
	derived int64

	mu      sync.Mutex
	owners  map[string]*heldOwner
	lastLog [heldLimits]time.Time
}

// heldOwner is one account's share.
type heldOwner struct {
	bytes atomic.Int64
	// over is overProcess for this account's limit.
	over atomic.Bool
	// queues are the account's open queues, with heldBook.mu held.
	queues map[*heldQueue]struct{}
}

// heldQueue is one queue's share. A nil queue counts nothing and holds anything.
type heldQueue struct {
	s     *Server
	owner *heldOwner
	name  string // the account
	kind  heldKind
	// evict closes the queue's channel and drops what it holds. It runs on its own goroutine.
	evict func()

	mu sync.Mutex
	// n is what the queue holds; written with mu held.
	n atomic.Int64
	// closed is set once the queue has ended or been closed for a limit: it counts no more.
	closed bool
}

// heldOpen opens the count for a queue held for owner. evict is how the queue's channel is closed
// when a limit picks it.
func (s *Server) heldOpen(owner string, kind heldKind, evict func()) *heldQueue {
	if s == nil {
		return nil
	}
	b := &s.held
	b.once.Do(s.heldStart)
	q := &heldQueue{s: s, name: owner, kind: kind, evict: evict}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.owners == nil {
		b.owners = map[string]*heldOwner{}
	}
	o := b.owners[owner]
	if o == nil {
		o = &heldOwner{queues: map[*heldQueue]struct{}{}}
		b.owners[owner] = o
	}
	o.queues[q] = struct{}{}
	q.owner = o
	return q
}

// heldStart works out the process's limit and says what the limits are.
func (s *Server) heldStart() {
	read := s.readMemory
	if read == nil {
		read = func() (memoryUse, error) { return readMemory("/sys/fs/cgroup") }
	}
	if s.HeldProcess == 0 {
		if u, err := read(); err == nil {
			s.held.derived = int64(float64(u.limit) * heldProcessShare)
		}
	}
	account, process := s.heldLimits()
	mib := func(n int64) string {
		if n <= 0 {
			return "no limit"
		}
		return strconv.FormatInt(n>>20, 10) + " MiB"
	}
	what := "closes the heaviest channel"
	if s.HeldLogOnly {
		what = "is only logged"
	}
	s.logf("held: the relay holds %s for one account and %s for all of them: more %s", mib(account), mib(process), what)
}

// heldLimits is how much may be held for one account and for all of them; zero is no limit.
func (s *Server) heldLimits() (account, process int64) {
	switch account = s.HeldAccount; {
	case account == 0:
		account = DefaultHeldAccount
	case account < 0:
		account = 0
	}
	switch process = s.HeldProcess; {
	case process == 0:
		process = s.held.derived
	case process < 0:
		process = 0
	}
	return account, process
}

// add counts n more bytes as held. False when the queue is to keep nothing more: it has
// ended, or it was closed for a limit, by this frame or before it.
func (q *heldQueue) add(n int) bool {
	if q == nil {
		return true
	}
	b := &q.s.held
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	q.n.Add(int64(n))
	mine := q.owner.bytes.Add(int64(n))
	total := b.total.Add(int64(n))
	b.kinds[q.kind].Add(int64(n))
	q.mu.Unlock()
	raise(&b.peakAccount, mine)
	raise(&b.peakTotal, total)
	account, process := q.s.heldLimits()
	if (account > 0 && mine > account) || (process > 0 && total > process) {
		return q.s.heldOver(q, account, process)
	}
	return true
}

// sub counts n bytes as let go: written, or dropped.
func (q *heldQueue) sub(n int) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.less(min(int64(n), q.n.Load()))
}

// less takes n bytes off the queue, its account and the process. q.mu is held.
func (q *heldQueue) less(n int64) {
	b := &q.s.held
	q.n.Add(-n)
	mine := q.owner.bytes.Add(-n)
	total := b.total.Add(-n)
	b.kinds[q.kind].Add(-n)
	// An excursion is over once what is held has fallen well back under the limit.
	account, process := q.s.heldLimits()
	if q.owner.over.Load() && mine <= account/2 {
		q.owner.over.Store(false)
	}
	if b.overProcess.Load() && total <= process/2 {
		b.overProcess.Store(false)
	}
}

// end is the queue going away: whatever it still held is counted as let go.
func (q *heldQueue) end() {
	if q == nil {
		return
	}
	b := &q.s.held
	b.mu.Lock()
	defer b.mu.Unlock()
	q.release()
}

// release closes the queue's count and returns what it held. heldBook.mu is held.
func (q *heldQueue) release() (freed int64, ok bool) {
	b := &q.s.held
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, false
	}
	q.closed = true
	freed = q.n.Load()
	q.less(freed)
	delete(q.owner.queues, q)
	if len(q.owner.queues) == 0 && b.owners[q.name] == q.owner {
		delete(b.owners, q.name)
	}
	return freed, true
}

// heldOver is called when a frame added to q took its account or the process past a limit.
// It closes the heaviest queue of the account that is over, or of the heaviest account when
// the process is over, and reports whether q may keep the frame. With Server.HeldLogOnly the
// excursion is counted and logged, and nothing is closed.
func (s *Server) heldOver(q *heldQueue, account, process int64) bool {
	b := &s.held
	if s.HeldLogOnly {
		if account > 0 && q.owner.bytes.Load() > account && q.owner.over.CompareAndSwap(false, true) {
			s.heldLogged(q.owner, heldOverAccount)
		}
		if process > 0 && b.total.Load() > process && b.overProcess.CompareAndSwap(false, true) {
			s.heldLogged(nil, heldOverProcess)
		}
		return true
	}
	var victims []*heldQueue
	keep := true
	b.mu.Lock()
	for range heldRounds {
		var from *heldOwner
		limit := heldOverAccount
		switch {
		case account > 0 && q.owner.bytes.Load() > account:
			from = q.owner
		case process > 0 && b.total.Load() > process:
			from, limit = b.heaviest(), heldOverProcess
		}
		if from == nil {
			break
		}
		v := from.heaviest()
		if v == nil {
			break
		}
		held, total := from.bytes.Load(), b.total.Load()
		freed, ok := v.release()
		if !ok {
			break
		}
		b.closed[limit].Add(1)
		if b.due(limit) {
			s.logf("held: %d MiB held for one account and %d MiB for all, past the limit for the %s: closed its heaviest channel (%d MiB waiting for a %s)",
				held>>20, total>>20, heldLimitNames[limit], freed>>20, heldKindNames[v.kind])
		}
		victims = append(victims, v)
		if v == q {
			keep = false
		}
	}
	b.mu.Unlock()
	for _, v := range victims {
		// Off this goroutine: it is a socket's read loop, and closing a channel takes locks
		// the caller may hold. What the queue held is already counted as let go.
		go v.evict()
	}
	return keep
}

// heldLogged counts one excursion past a limit while limits only log. from is the account
// that is over; nil, for the process's limit, is the heaviest.
func (s *Server) heldLogged(from *heldOwner, limit int) {
	b := &s.held
	b.logged[limit].Add(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if from == nil {
		from = b.heaviest()
	}
	if from == nil || !b.due(limit) {
		return
	}
	if v := from.heaviest(); v != nil {
		s.logf("held: %d MiB held for one account and %d MiB for all, past the limit for the %s: its heaviest channel (%d MiB waiting for a %s) would be closed",
			from.bytes.Load()>>20, b.total.Load()>>20, heldLimitNames[limit], v.n.Load()>>20, heldKindNames[v.kind])
	}
}

// due reports whether a limit may be logged about now. heldBook.mu is held.
func (b *heldBook) due(limit int) bool {
	now := time.Now()
	if now.Sub(b.lastLog[limit]) < heldLogEvery {
		return false
	}
	b.lastLog[limit] = now
	return true
}

// heaviest is the account that holds the most. heldBook.mu is held.
func (b *heldBook) heaviest() *heldOwner {
	var most *heldOwner
	for _, o := range b.owners {
		if most == nil || o.bytes.Load() > most.bytes.Load() {
			most = o
		}
	}
	return most
}

// heaviest is the account's queue that holds the most. heldBook.mu is held.
func (o *heldOwner) heaviest() *heldQueue {
	var most *heldQueue
	for q := range o.queues {
		if most == nil || q.n.Load() > most.n.Load() {
			most = q
		}
	}
	return most
}

// heldPeaks is the most held at once by the process and by any one account since it was last
// asked: what a gauge read every few seconds would miss. Never less than what is held now.
func (s *Server) heldPeaks() (process, account int64) {
	b := &s.held
	process = max(b.peakTotal.Swap(0), b.total.Load())
	account = b.peakAccount.Swap(0)
	b.mu.Lock()
	if o := b.heaviest(); o != nil {
		account = max(account, o.bytes.Load())
	}
	b.mu.Unlock()
	return process, account
}

// raise sets v to n if n is more.
func raise(v *atomic.Int64, n int64) {
	for {
		old := v.Load()
		if n <= old || v.CompareAndSwap(old, n) {
			return
		}
	}
}
