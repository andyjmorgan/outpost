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
	history []kept
	ref     level             // the last point kept for a change
	prev    *wire.HostMetrics // the last sample, for network rates
	prevAt  time.Time
}

// Keep samples lightly until ctx ends, remembering the last HistoryWindow.
func (s *Service) Keep(ctx context.Context) {
	sampler := NewSampler()
	ticker := time.NewTicker(HistoryInterval)
	defer ticker.Stop()
	for {
		sample := sampler.Light(ctx, Warmup)
		if ctx.Err() != nil {
			return
		}
		s.keep(sample, time.Now())
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// A light sample enters history only when it moves past one of these since the last point that
// did; otherwise it replaces the tail, so a flat run is two points (its start and now). A run is cut
// at MaxGap so its start never falls out of the window while it lasts.
var (
	CPUStep  = 2.0  // percentage points of CPU in use
	MemStep  = 2.0  // percentage points of memory used
	LoadStep = 0.04 // fraction of the 1-minute load (at least 0.05)
	NetStep  = 0.05 // fraction of the receive or send rate (at least 1 KiB/s)
	MaxGap   = time.Minute
)

type kept struct {
	at     time.Time
	sample wire.HostMetrics
	hold   bool // an unchanged sample the next unchanged one may replace
}

// level is what the change test compares.
type level struct {
	cpu, mem, load float64
	net            map[string][2]float64 // receive and send bytes/s per interface
	rated          bool
}

func (s *Service) levelOf(m wire.HostMetrics, now time.Time) level {
	l := level{cpu: 100 - m.CPU.Idle}
	if m.Memory.Total > 0 {
		l.mem = float64(m.Memory.Used) / float64(m.Memory.Total) * 100
	}
	if len(m.Load) > 0 {
		l.load = m.Load[0]
	}
	dt := now.Sub(s.prevAt).Seconds()
	if s.prev == nil || dt <= 0 {
		return l
	}
	prev := map[string]wire.HostMetricsNet{}
	for _, n := range s.prev.Net {
		prev[n.Iface] = n
	}
	// Each interface on its own: busy bridges would otherwise hide a burst on the one the page plots.
	l.net, l.rated = map[string][2]float64{}, true
	for _, n := range m.Net {
		if p, ok := prev[n.Iface]; ok {
			l.net[n.Iface] = [2]float64{max(float64(n.RxBytes-p.RxBytes), 0) / dt, max(float64(n.TxBytes-p.TxBytes), 0) / dt}
		}
	}
	return l
}

func moved(cur, ref, frac, floor float64) bool {
	d := cur - ref
	if d < 0 {
		d = -d
	}
	return d > max(frac*ref, floor)
}

func (l level) changed(ref level) bool {
	if !l.rated || !ref.rated || moved(l.cpu, ref.cpu, 0, CPUStep) || moved(l.mem, ref.mem, 0, MemStep) ||
		moved(l.load, ref.load, LoadStep, 0.05) {
		return true
	}
	for iface, r := range l.net {
		was := ref.net[iface] // an interface that just appeared is measured from zero
		if moved(r[0], was[0], NetStep, 1024) || moved(r[1], was[1], NetStep, 1024) {
			return true
		}
	}
	for iface, was := range ref.net {
		if _, ok := l.net[iface]; !ok && (was[0] > 1024 || was[1] > 1024) {
			return true
		}
	}
	return false
}

// keep adds one light sample to the history, or lets it stand in for the flat one before it.
func (s *Service) keep(sample wire.HostMetrics, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.levelOf(sample, now)
	s.prev, s.prevAt = &sample, now
	drop := 0
	for drop < len(s.history) && now.Sub(s.history[drop].at) > HistoryWindow {
		drop++
	}
	s.history = s.history[drop:]
	n := len(s.history)
	if n > 0 && !l.changed(s.ref) {
		tail := &s.history[n-1]
		if tail.hold && n > 1 && now.Sub(s.history[n-2].at) < MaxGap {
			*tail = kept{now, sample, true}
			return
		}
		s.history = append(s.history, kept{now, sample, true})
		return
	}
	s.ref = l
	s.history = append(s.history, kept{now, sample, false})
}

// History is what is remembered, oldest first. Only samples that moved are kept, so they are
// unevenly spaced; a flat stretch is its first sample and its latest.
func (s *Service) History() []wire.HostMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]wire.HostMetrics, len(s.history))
	for i, k := range s.history {
		out[i] = k.sample
	}
	return out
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
