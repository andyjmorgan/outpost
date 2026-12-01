// Package feed carries a harness runtime's events to the session service. A runtime has several
// goroutines that report things (the reader of the CLI's output, a ticker for streamed text,
// timers, Open itself), and the service reads them from one channel. This package is the only
// thing that sends on that channel and the only thing that closes it, so no sender can ever
// meet a closed channel, and a sender never waits on a reader: the reader of the CLI's output
// must keep reading (an answer the runtime is waiting for may be behind the events it has
// already read), so events are queued without bound and delivered by one goroutine of its own.
package feed

import (
	"bytes"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Interval is how often held streaming updates are let through.
const Interval = 50 * time.Millisecond

type Feed struct {
	out  chan session.AdapterEvent
	wake chan struct{}
	stop chan struct{}

	mu       sync.Mutex
	queue    []session.AdapterEvent
	held     map[string]session.AdapterEvent // the latest streaming update per item, not yet sent
	order    []string
	final    []session.AdapterEvent
	holds    int
	ending   bool
	stopped  bool
	stopOnce sync.Once
}

// New starts a feed. Its events come out of Events until Finish (and every Hold) or Stop.
func New() *Feed {
	f := &Feed{out: make(chan session.AdapterEvent), wake: make(chan struct{}, 1), stop: make(chan struct{}), held: map[string]session.AdapterEvent{}}
	go f.pump()
	go f.tick()
	return f
}

func (f *Feed) Events() <-chan session.AdapterEvent { return f.out }

func streaming(e session.AdapterEvent) bool {
	return e.Kind == session.EventItem && e.Item != nil && e.Item.Status == session.ItemRunning && bytes.Contains(e.Item.Body, []byte(`"streaming":true`))
}

// Send queues an event and returns at once. Streaming text arrives as a flood of small updates
// to one item, so those are held and only the latest is let through, every Interval or as soon
// as anything else is sent. Once the feed has finished, an event is dropped: the process it was
// about is gone.
func (f *Feed) Send(e session.AdapterEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped || (f.ending && f.holds == 0) {
		return
	}
	if streaming(e) {
		if _, ok := f.held[e.Item.Key]; !ok {
			f.order = append(f.order, e.Item.Key)
		}
		f.held[e.Item.Key] = e
		return
	}
	if e.Kind == session.EventItem && e.Item != nil {
		delete(f.held, e.Item.Key) // this update replaces whatever was held for the item
	}
	f.release()
	f.queue = append(f.queue, e)
	f.poke()
}

// release moves the held updates to the queue, in the order their items first appeared.
// Caller holds mu.
func (f *Feed) release() {
	for _, key := range f.order {
		if e, ok := f.held[key]; ok {
			f.queue = append(f.queue, e)
			delete(f.held, key)
		}
	}
	f.order = f.order[:0]
}

func (f *Feed) poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Hold keeps the feed open past Finish until the returned function is called, so a caller that
// is still reporting (Open, telling the service which conversation it opened) is not cut off by
// a process that exits under it. Whatever Finish was given still comes last.
func (f *Feed) Hold() (release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped || (f.ending && f.holds == 0) {
		return func() {}
	}
	f.holds++
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			if f.holds--; f.holds == 0 && f.ending {
				f.release()
			}
			f.poke()
			f.mu.Unlock()
		})
	}
}

// Finish says the process is gone. last is delivered after everything already sent (and
// everything sent under a Hold), and then the channel is closed.
func (f *Feed) Finish(last ...session.AdapterEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ending || f.stopped {
		return
	}
	f.release()
	f.final, f.ending = last, true
	f.poke()
}

// Stop closes the feed without delivering what is left. It is for a runtime nobody reads
// events from (a catalog probe, or an Open that failed), whose queue would otherwise wait for a
// reader forever.
func (f *Feed) Stop() {
	f.mu.Lock()
	f.stopped = true
	f.mu.Unlock()
	f.stopOnce.Do(func() { close(f.stop) })
}

func (f *Feed) pump() {
	defer close(f.out)
	for {
		f.mu.Lock()
		var next session.AdapterEvent
		have := false
		switch {
		case f.stopped:
		case len(f.queue) > 0:
			next, have = f.queue[0], true
			f.queue[0] = session.AdapterEvent{}
			f.queue = f.queue[1:]
		case f.ending && f.holds == 0 && len(f.final) > 0:
			next, have = f.final[0], true
			f.final = f.final[1:]
		case f.ending && f.holds == 0:
			f.mu.Unlock()
			return
		}
		stopped := f.stopped
		f.mu.Unlock()
		if stopped {
			return
		}
		if !have {
			select {
			case <-f.wake:
			case <-f.stop:
			}
			continue
		}
		select {
		case f.out <- next:
		case <-f.stop:
			return
		}
	}
}

func (f *Feed) tick() {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		select {
		case <-f.stop:
			return
		case <-t.C:
		}
		f.mu.Lock()
		done := f.ending && f.holds == 0
		if len(f.order) > 0 {
			f.release()
			f.poke()
		}
		f.mu.Unlock()
		if done {
			return
		}
	}
}
