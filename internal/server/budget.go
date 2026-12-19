package server

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// What one account may cost this process, apart from its sockets (holdSocket).
//
// Bytes: every frame the relay holds for a reader that has not taken it yet (a client's queue
// from its machine, a machine's queue from its client, either end of a machine-to-machine
// channel) counts against the account the channel belongs to. Past the account's budget the
// channel that would go over is closed for falling behind, as a full queue is, so an account
// that reads slowly loses its own channels and never fills the process for everyone. Near the
// memory limit (memshed.go) the account holding the most is cut back first.
//
// Lookups: a dial costs the relay a database lookup before it can be refused. Dials that find
// nothing (no such machine, not the account's, not connected) are metered per account, so a
// client that dials ids it does not own as fast as it can waits, and costs the shared database
// pool a bounded rate.

const (
	// DefaultAccountQueueBytes is how much one account may have waiting in the relay's queues
	// at one process, unless Server.AccountQueueBytes says otherwise: two of the largest
	// messages a channel carries (securechannel.MaxMessage) on each of two channels. What a
	// person's apps have waiting is usually under a megabyte, since uploads stay 1 MiB ahead
	// of stream.ack and files are read in 1 MiB pieces.
	DefaultAccountQueueBytes = 128 << 20
	// DefaultRefusedDials is how many dials one account may have looked up and refused per
	// minute at one process, unless Server.RefusedDials says otherwise; as many may be looked
	// up at once. A dial that finds the account's own machine online costs nothing here.
	// Apps dial only machines the server lists as online, so refusals are rare: a machine
	// that went offline a moment ago.
	DefaultRefusedDials = 60
	// shedEvictFloor is how much an account must have waiting before it is cut back while
	// the process is near its memory limit: well above what a person's apps hold.
	shedEvictFloor = 8 << 20
)

// accountQueues counts what each account has waiting in the relay's queues at this process.
type accountQueues struct {
	limit int64 // below one: no limit
	// closed counts channels closed because their account was over its budget, and evicted
	// those closed while the process was near its memory limit.
	closed, evicted atomic.Int64

	mu       sync.Mutex
	accounts map[string]*accountUse
}

type accountUse struct {
	owner string
	mu    sync.Mutex
	bytes int64
	// holds are the account's queues that are open, with what each has waiting.
	holds map[*queueHold]struct{}
}

// queueHold is one queue's part of its account's budget. A nil hold counts nothing.
type queueHold struct {
	q     *accountQueues
	a     *accountUse
	evict func()
	// n is what waits in the queue and ended whether it has closed, with a.mu held.
	n     int64
	ended bool
	// over is set the first time the queue found its account full.
	over bool
}

// queues is the process's account budget, made on first use from Server.AccountQueueBytes.
func (s *Server) queues() *accountQueues {
	s.queuesOnce.Do(func() {
		limit := s.AccountQueueBytes
		if limit == 0 {
			limit = DefaultAccountQueueBytes
		}
		s.accountQueues = &accountQueues{limit: limit, accounts: map[string]*accountUse{}}
	})
	return s.accountQueues
}

// hold opens a queue of owner's. evict closes its channel for falling behind; it must not
// wait for a write. A nil budget gives a nil hold.
func (q *accountQueues) hold(owner string, evict func()) *queueHold {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	a := q.accounts[owner]
	if a == nil {
		a = &accountUse{owner: owner, holds: map[*queueHold]struct{}{}}
		q.accounts[owner] = a
	}
	h := &queueHold{q: q, a: a, evict: evict}
	a.mu.Lock()
	a.holds[h] = struct{}{}
	a.mu.Unlock()
	q.mu.Unlock()
	return h
}

// take counts n more bytes waiting. ok is false when the account has no room for them; one
// frame always fits an account with nothing waiting. ended is set when the queue has closed,
// and nothing is counted.
func (h *queueHold) take(n int) (ok, ended bool) {
	if h == nil {
		return true, false
	}
	a := h.a
	a.mu.Lock()
	defer a.mu.Unlock()
	if h.ended {
		return false, true
	}
	if h.q.limit > 0 && a.bytes > 0 && a.bytes+int64(n) > h.q.limit {
		if !h.over {
			h.over = true
			h.q.closed.Add(1)
		}
		return false, false
	}
	h.n += int64(n)
	a.bytes += int64(n)
	return true, false
}

// give counts n bytes taken out of the queue.
func (h *queueHold) give(n int) {
	if h == nil {
		return
	}
	a := h.a
	a.mu.Lock()
	if !h.ended {
		h.n -= int64(n)
		a.bytes -= int64(n)
	}
	a.mu.Unlock()
}

// end closes the queue: whatever still waits in it no longer counts. It is safe to call twice.
func (h *queueHold) end() {
	if h == nil {
		return
	}
	q, a := h.q, h.a
	q.mu.Lock()
	a.mu.Lock()
	if !h.ended {
		h.ended = true
		a.bytes -= h.n
		h.n = 0
		delete(a.holds, h)
		if len(a.holds) == 0 && q.accounts[a.owner] == a {
			delete(q.accounts, a.owner)
		}
	}
	a.mu.Unlock()
	q.mu.Unlock()
}

// held is what owner has waiting at this process.
func (q *accountQueues) held(owner string) int64 {
	q.mu.Lock()
	a := q.accounts[owner]
	q.mu.Unlock()
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.bytes
}

// total is what every account has waiting at this process.
func (q *accountQueues) total() int64 {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	accounts := make([]*accountUse, 0, len(q.accounts))
	for _, a := range q.accounts {
		accounts = append(accounts, a)
	}
	q.mu.Unlock()
	var n int64
	for _, a := range accounts {
		a.mu.Lock()
		n += a.bytes
		a.mu.Unlock()
	}
	return n
}

// evictHeaviest closes the channels of the account with the most waiting, largest first, until
// it holds under floor. Nothing happens when no account holds floor or more. It reports what
// the account held, zero when nothing was closed.
func (q *accountQueues) evictHeaviest(floor int64) (held int64) {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	var top *accountUse
	for _, a := range q.accounts {
		a.mu.Lock()
		if a.bytes >= floor && (top == nil || a.bytes > held) {
			top, held = a, a.bytes
		}
		a.mu.Unlock()
	}
	q.mu.Unlock()
	if top == nil {
		return 0
	}
	top.mu.Lock()
	holds := make([]*queueHold, 0, len(top.holds))
	for h := range top.holds {
		if h.n > 0 {
			holds = append(holds, h)
		}
	}
	slices.SortFunc(holds, func(x, y *queueHold) int {
		switch {
		case x.n > y.n:
			return -1
		case x.n < y.n:
			return 1
		}
		return 0
	})
	left := top.bytes
	var cut []*queueHold
	for _, h := range holds {
		if left < floor {
			break
		}
		left -= h.n
		cut = append(cut, h)
	}
	top.mu.Unlock()
	if len(cut) == 0 {
		return 0
	}
	for _, h := range cut {
		q.evicted.Add(1)
		h.evict()
	}
	return held
}

// dialLimits meters each account's dials that are looked up and refused at this process: a
// token bucket of per tokens, refilled at per a minute. A dial takes a token before its lookup
// and gives it back when the lookup finds the account's own machine.
type dialLimits struct {
	per int // below one: no limit
	// waited counts dials that had to wait for a token.
	waited atomic.Int64

	mu      sync.Mutex
	buckets map[string]*dialBucket
	now     func() time.Time
}

type dialBucket struct {
	tokens float64
	at     time.Time
}

// dialLimitsSweep is how many accounts' buckets are kept before full ones are dropped.
const dialLimitsSweep = 1024

func (s *Server) dials() *dialLimits {
	s.dialsOnce.Do(func() {
		per := s.RefusedDials
		if per == 0 {
			per = DefaultRefusedDials
		}
		s.dialLimits = &dialLimits{per: per, buckets: map[string]*dialBucket{}, now: time.Now}
	})
	return s.dialLimits
}

// refill brings b up to date; d.mu is held.
func (d *dialLimits) refill(b *dialBucket, now time.Time) {
	b.tokens = min(float64(d.per), b.tokens+now.Sub(b.at).Minutes()*float64(d.per))
	b.at = now
}

// bucket is owner's bucket, made full; d.mu is held.
func (d *dialLimits) bucket(owner string, now time.Time) *dialBucket {
	b := d.buckets[owner]
	if b != nil {
		d.refill(b, now)
		return b
	}
	if len(d.buckets) >= dialLimitsSweep {
		for k, o := range d.buckets {
			if d.refill(o, now); o.tokens >= float64(d.per) {
				delete(d.buckets, k)
			}
		}
	}
	b = &dialBucket{tokens: float64(d.per), at: now}
	d.buckets[owner] = b
	return b
}

// take waits for one of owner's tokens, or for ctx to end.
func (d *dialLimits) take(ctx context.Context, owner string) error {
	if d == nil || d.per < 1 {
		return nil
	}
	counted := false
	for {
		d.mu.Lock()
		now := d.now()
		b := d.bucket(owner, now)
		if b.tokens >= 1 {
			b.tokens--
			d.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - b.tokens) / float64(d.per) * float64(time.Minute))
		d.mu.Unlock()
		if !counted {
			counted = true
			d.waited.Add(1)
		}
		t := time.NewTimer(max(wait, time.Millisecond))
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// give returns a token whose lookup found the account's own machine.
func (d *dialLimits) give(owner string) {
	if d == nil || d.per < 1 {
		return
	}
	d.mu.Lock()
	b := d.bucket(owner, d.now())
	b.tokens = min(float64(d.per), b.tokens+1)
	d.mu.Unlock()
}
