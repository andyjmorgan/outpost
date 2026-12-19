// Package catalog answers what a harness offers on this machine: its models, and the signed-in
// account's usage limits (docs/contract.md, section 10). Each harness plugs in a Provider; the
// service caches what the providers say and never runs inside a session.
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/profiles"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Why a harness has no limits to show.
const (
	ReasonUnsupported = "unsupported" // the account has none (an API key, say)
	ReasonFailed      = "failed"      // the CLI could not be asked
)

// Model is one entry of a harness's model picker.
type Model struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Efforts     []string `json:"efforts,omitempty"`
	Default     bool     `json:"default,omitempty"`
	// Resolved is the full model name ID stands for, when ID is an alias. A session reports
	// the name it is running, which may be this rather than the alias it was asked for.
	Resolved string `json:"resolved,omitempty"`
}

// Limit is one usage window of the signed-in account.
type Limit struct {
	Group         string  `json:"group,omitempty"`
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	UsedPercent   float64 `json:"usedPercent"`             // 0 to 100
	ResetsAt      string  `json:"resetsAt,omitempty"`      // RFC 3339
	WindowSeconds int64   `json:"windowSeconds,omitempty"` // how long the window is
}

// AccountKey identifies a provider seat without publishing the provider's raw IDs.
func AccountKey(provider, user, workspace string) string {
	if user == "" || workspace == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(provider + "\x00" + user + "\x00" + workspace))
	return hex.EncodeToString(digest[:])
}

// Usage is what a provider knows about the account's limits. Reason is set when Limits is empty.
type Usage struct {
	AccountKey string
	Limits     []Limit
	Plan       string
	Reason     string
}

// Provider asks one harness's CLI. Calls may take seconds and may start a process; the service
// caches them. A harness whose CLI pushes limit changes reports them with Service.Observe.
//
// Codex fits this with app-server `model/list` for Models and `account/rateLimits/read` (plus
// `account/read` for the plan) for Usage, and Observe for `account/rateLimits/updated`.
type Provider interface {
	Harness() string
	Models(ctx context.Context) ([]Model, error)
	Usage(ctx context.Context) (Usage, error)
}

// ModelsResult answers models.list.
type ModelsResult struct {
	Models    []Model `json:"models"`
	FetchedAt string  `json:"fetchedAt"`
}

// UsageResult answers usage.read.
type UsageResult struct {
	Limits     []Limit `json:"limits"`
	AccountKey string  `json:"accountKey,omitempty"`
	Plan       string  `json:"plan,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	FetchedAt  string  `json:"fetchedAt"`
}

// ErrUnknownHarness is returned for a harness with no provider.
var ErrUnknownHarness = errors.New("no such harness on this machine")

// Service caches each provider's answers and serves them to clients.
type Service struct {
	// How long an answer is served before the CLI is asked again.
	ModelsTTL, UsageTTL time.Duration
	// Timeout bounds one question to a CLI.
	Timeout time.Duration
	Logf    func(format string, args ...any)

	now func() time.Time

	mu        sync.Mutex
	providers map[profiles.Ref]Provider
	models    map[profiles.Ref]*entry[ModelsResult]
	usage     map[profiles.Ref]*entry[UsageResult]
}

// entry is one cached answer and the call refreshing it, if any.
type entry[T any] struct {
	value   *T
	fetched time.Time
	flight  *flight[T]
}

type flight[T any] struct {
	done  chan struct{}
	value T
	err   error
}

// New makes a service over these providers.
func New(providers ...Provider) *Service {
	s := &Service{ModelsTTL: 10 * time.Minute, UsageTTL: 5 * time.Minute, Timeout: 45 * time.Second, now: time.Now,
		providers: map[profiles.Ref]Provider{}, models: map[profiles.Ref]*entry[ModelsResult]{}, usage: map[profiles.Ref]*entry[UsageResult]{}}
	for _, p := range providers {
		s.Add("", p)
	}
	return s
}

// Add plugs in a harness.
func (s *Service) Add(profile string, p Provider) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.providers[profiles.Ref{Harness: p.Harness(), Name: profile}] = p
}

func (s *Service) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// cached returns the answer for a harness: the cached one while it is fresh, else the provider's,
// asked once however many callers are waiting. The question runs on its own clock, so a caller
// that goes away does not cancel it for the others. A failed refresh keeps the last good answer.
func cached[T any](ctx context.Context, s *Service, table map[profiles.Ref]*entry[T], ref profiles.Ref, ttl time.Duration,
	fetch func(context.Context, Provider) (T, error)) (T, error) {
	var zero T
	s.mu.Lock()
	p := s.providers[ref]
	if p == nil {
		s.mu.Unlock()
		return zero, ErrUnknownHarness
	}
	e := table[ref]
	if e == nil {
		e = &entry[T]{}
		table[ref] = e
	}
	if e.value != nil && s.now().Sub(e.fetched) < ttl {
		v := *e.value
		s.mu.Unlock()
		return v, nil
	}
	f := e.flight
	if f == nil {
		f = &flight[T]{done: make(chan struct{})}
		e.flight = f
		go func() {
			fctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
			defer cancel()
			v, err := fetch(fctx, p)
			s.mu.Lock()
			switch {
			case err == nil:
				e.value, e.fetched = &v, s.now()
			case e.value != nil:
				s.logf("catalog: %v: keeping the last answer: %v", ref, err)
				v, err = *e.value, nil
			}
			f.value, f.err = v, err
			e.flight = nil
			s.mu.Unlock()
			close(f.done)
		}()
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.value, f.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Models lists the models a harness offers.
func (s *Service) Models(ctx context.Context, harness, profile string) (ModelsResult, error) {
	return cached(ctx, s, s.models, profiles.Ref{Harness: harness, Name: profile}, s.ModelsTTL, func(ctx context.Context, p Provider) (ModelsResult, error) {
		models, err := p.Models(ctx)
		if err != nil {
			return ModelsResult{}, err
		}
		if models == nil {
			models = []Model{}
		}
		return ModelsResult{Models: models, FetchedAt: stamp(s.now())}, nil
	})
}

// Usage reads the account's limits for a harness. A CLI that cannot be asked is not an error to
// a client: it gets no limits and the reason.
func (s *Service) Usage(ctx context.Context, harness, profile string) (UsageResult, error) {
	res, err := cached(ctx, s, s.usage, profiles.Ref{Harness: harness, Name: profile}, s.UsageTTL, func(ctx context.Context, p Provider) (UsageResult, error) {
		u, err := p.Usage(ctx)
		if err != nil {
			return UsageResult{}, err
		}
		out := UsageResult{AccountKey: u.AccountKey, Limits: u.Limits, Plan: u.Plan, Reason: u.Reason, FetchedAt: stamp(s.now())}
		if out.Limits == nil {
			out.Limits = []Limit{}
		}
		if len(out.Limits) == 0 && out.Reason == "" {
			out.Reason = ReasonUnsupported
		}
		return out, nil
	})
	if err != nil && !errors.Is(err, ErrUnknownHarness) && ctx.Err() == nil {
		s.logf("catalog: %s usage: %v", harness, err)
		return UsageResult{Limits: []Limit{}, Reason: ReasonFailed, FetchedAt: stamp(s.now())}, nil
	}
	return res, err
}

// Observe merges limits a harness reported by itself (during a turn) into what usage.read
// returns, by id. It does not postpone the next full read.
func (s *Service) Observe(harness, profile, accountKey string, limits []Limit) {
	if len(limits) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.usage[profiles.Ref{Harness: harness, Name: profile}]
	if accountKey == "" || e == nil || e.value == nil || e.value.AccountKey != accountKey {
		return
	}
	next := *e.value
	merged := append([]Limit(nil), next.Limits...)
	for _, l := range limits {
		found := false
		for i := range merged {
			if merged[i].ID == l.ID {
				merged[i], found = l, true
			}
		}
		if !found {
			merged = append(merged, l)
		}
	}
	next.Limits, next.Reason, next.FetchedAt = merged, "", stamp(s.now())
	e.value = &next
}

// SetModels replaces the cached model list of a harness with one its CLI pushed by itself, and
// starts its time to live again. An empty list, or a harness with no provider, is ignored.
func (s *Service) SetModels(harness, profile string, models []Model) {
	if len(models) == 0 {
		return
	}
	ref := profiles.Ref{Harness: harness, Name: profile}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providers[ref] == nil {
		return
	}
	e := s.models[ref]
	if e == nil {
		e = &entry[ModelsResult]{}
		s.models[ref] = e
	}
	now := s.now()
	e.value, e.fetched = &ModelsResult{Models: append([]Model(nil), models...), FetchedAt: stamp(now)}, now
}

// Register adds models.list and usage.read to a router.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodModelsList, rpc.Typed(func(c *rpc.Call, p *wire.HarnessParams) (any, error) {
		res, err := s.Models(c.Ctx, string(p.Harness), wire.Val(p.Profile, ""))
		if err != nil {
			return nil, wireErr(err)
		}
		return res.wire(), nil
	}), false)
	r.Handle(wire.MethodUsageRead, rpc.Typed(func(c *rpc.Call, p *wire.HarnessParams) (any, error) {
		res, err := s.Usage(c.Ctx, string(p.Harness), wire.Val(p.Profile, ""))
		if err != nil {
			return nil, wireErr(err)
		}
		return res.wire(), nil
	}), false)
}

// The catalog's types are what the providers report and the service caches; each converts to
// its wire type, writing the same JSON (wire_test.go).

func (r ModelsResult) wire() wire.ModelsListResult {
	return wire.ModelsListResult{Models: wire.Each(r.Models, Model.wire), FetchedAt: r.FetchedAt}
}

func (m Model) wire() wire.CatalogModel {
	return wire.CatalogModel{ID: m.ID, Label: m.Label, Description: wire.Opt(m.Description), Efforts: m.Efforts,
		Default: wire.Opt(m.Default), Resolved: wire.Opt(m.Resolved)}
}

func (r UsageResult) wire() wire.UsageReadResult {
	return wire.UsageReadResult{AccountKey: wire.Opt(r.AccountKey), Limits: wire.Each(r.Limits, Limit.wire), Plan: wire.Opt(r.Plan), Reason: wire.Opt(r.Reason), FetchedAt: r.FetchedAt}
}

func (l Limit) wire() wire.CatalogLimit {
	return wire.CatalogLimit{ID: l.ID, Label: l.Label, Group: wire.Opt(l.Group), UsedPercent: l.UsedPercent, ResetsAt: wire.Opt(l.ResetsAt),
		WindowSeconds: wire.Opt(l.WindowSeconds)}
}

func wireErr(err error) error {
	if errors.Is(err, ErrUnknownHarness) {
		return &wire.Error{Code: wire.CodeNotFound, Message: err.Error()}
	}
	return &wire.Error{Code: wire.CodeAgentError, Message: err.Error()}
}
