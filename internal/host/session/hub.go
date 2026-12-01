package session

import (
	"sync"
	"sync/atomic"
)

// SubscriberBudget is how many events, and SubscriberBytes how many bytes of them, may wait for
// one subscriber before it is cut off. A slow client is told to resume; it never slows a
// session or another client.
const (
	SubscriberBudget = 1000
	SubscriberBytes  = 8 << 20
)

// Subscriber receives committed events in order.
type Subscriber struct {
	C      chan Event
	filter func(Event) bool
	hub    *Hub
	lost   atomic.Bool

	// The sizes of the events sent to C, oldest first. Whatever the client has taken off C is
	// dropped from the front when the next event is sent, so unsent is what still waits.
	sizes  []int
	unsent int
}

// Lost reports that the subscriber fell behind and was cut off: resume from the last sequence.
func (s *Subscriber) Lost() bool { return s.lost.Load() }

// Close stops delivery.
func (s *Subscriber) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	if _, ok := s.hub.subs[s]; ok {
		delete(s.hub.subs, s)
		close(s.C)
	}
}

// Hub fans committed events out to subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
}

func newHub() *Hub { return &Hub{subs: map[*Subscriber]struct{}{}} }

// Subscribe registers a subscriber for the events filter accepts (nil: all).
func (h *Hub) Subscribe(filter func(Event) bool) *Subscriber {
	s := &Subscriber{C: make(chan Event, SubscriberBudget), filter: filter, hub: h}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Publish delivers events without ever blocking the writer.
func (h *Hub) Publish(events []Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		for _, e := range events {
			if s.filter != nil && !s.filter(e) {
				continue
			}
			for len(s.sizes) > len(s.C) {
				s.unsent -= s.sizes[0]
				s.sizes = s.sizes[1:]
			}
			if s.unsent+len(e.Entity) > SubscriberBytes {
				s.lost.Store(true)
				delete(h.subs, s)
				close(s.C)
				break
			}
			select {
			case s.C <- e:
				s.sizes = append(s.sizes, len(e.Entity))
				s.unsent += len(e.Entity)
			default:
				s.lost.Store(true)
				delete(h.subs, s)
				close(s.C)
			}
			if s.lost.Load() {
				break
			}
		}
	}
}
