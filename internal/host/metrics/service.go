package metrics

import (
	"context"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Intervals (seconds).
const (
	DefaultInterval = 5
	MinInterval     = 1
	MaxInterval     = 3600
)

// Capability is the name host.hello lists for the metrics methods.
const Capability = "host.metrics"

// Warmup is how long the first CPU measurement of a snapshot or subscription runs.
var Warmup = 250 * time.Millisecond

// History is how far back the machine remembers, and how often it looks.
const (
	HistoryWindow   = 5 * time.Minute
	HistoryInterval = 5 * time.Second
)

// MethodHistory returns what the machine remembers, oldest first.
const MethodHistory = "host.metrics.history"

// Service holds the subscriptions, and the last few minutes of samples so that a page opened
// now starts with a chart rather than an empty one.
type Service struct {
	mu      sync.Mutex
	subs    map[string]context.CancelFunc
	history []wire.HostMetrics
}

// Keep samples lightly until ctx ends, remembering the last HistoryWindow.
func (s *Service) Keep(ctx context.Context) {
	sampler := NewSampler()
	ticker := time.NewTicker(HistoryInterval)
	defer ticker.Stop()
	keep := int(HistoryWindow / HistoryInterval)
	for {
		sample := sampler.Light(ctx, Warmup)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		s.history = append(s.history, sample)
		if len(s.history) > keep {
			s.history = append([]wire.HostMetrics(nil), s.history[len(s.history)-keep:]...)
		}
		s.mu.Unlock()
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// History is what is remembered, oldest first.
func (s *Service) History() []wire.HostMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wire.HostMetrics{}, s.history...)
}

// Register adds host.metrics.* to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodHostMetricsSubscribe, rpc.Typed(s.Subscribe), false)
	r.Handle(wire.MethodHostMetricsUnsubscribe, rpc.Typed(s.Unsubscribe), false)
	r.Handle(wire.MethodHostMetricsSnapshot, rpc.Typed(s.Snapshot), false)
	r.Handle(MethodHistory, func(*rpc.Call) (any, error) {
		return map[string]any{"samples": s.History()}, nil
	}, false)
}

// Active is the number of live subscriptions.
func (s *Service) Active() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subs)
}

// Snapshot answers host.metrics.snapshot.
func (s *Service) Snapshot(c *rpc.Call, _ *struct{}) (wire.HostMetrics, error) {
	return NewSampler().Sample(c.Ctx, Warmup), nil
}

// Subscribe answers host.metrics.subscribe; samples follow on the call's connection.
func (s *Service) Subscribe(c *rpc.Call, p *wire.HostMetricsSubscribeParams) (wire.HostMetricsSubscribeResult, error) {
	interval := min(max(wire.Val(p.IntervalSeconds, DefaultInterval), MinInterval), MaxInterval)
	id := "metrics-" + wire.NewUUID()
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[string]context.CancelFunc{}
	}
	s.subs[id] = cancel
	s.mu.Unlock()
	c.After(func() { go s.run(ctx, id, c.Mux, time.Duration(interval)*time.Second) })
	return wire.HostMetricsSubscribeResult{SubscriptionID: id, IntervalSeconds: interval}, nil
}

// Unsubscribe answers host.metrics.unsubscribe.
func (s *Service) Unsubscribe(_ *rpc.Call, p *wire.HostMetricsUnsubscribeParams) (wire.OkResult, error) {
	if !s.stop(p.SubscriptionID) {
		return wire.OkResult{}, wire.Errorf(wire.CodeNotFound, "no metrics subscription %s", p.SubscriptionID)
	}
	return wire.OkResult{Ok: true}, nil
}

func (s *Service) stop(id string) bool {
	s.mu.Lock()
	cancel, ok := s.subs[id]
	delete(s.subs, id)
	s.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// run samples at once, then every interval, until unsubscribed or the connection ends.
func (s *Service) run(ctx context.Context, id string, mux *channel.Mux, interval time.Duration) {
	defer s.stop(id)
	sampler := NewSampler()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		sample := sampler.Sample(ctx, Warmup)
		if ctx.Err() != nil {
			return
		}
		if err := mux.Notify(wire.MethodHostMetrics, sample); err != nil {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		case <-mux.Done():
			return
		}
	}
}
