package session

import (
	"context"
	"errors"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The client API (docs/contract.md, section 5), served to a client over its encrypted channel.
const (
	MethodSessionsWatch      = "sessions.watch"
	MethodSessionSubscribe   = "session.subscribe"
	MethodSessionPage        = "session.page"
	MethodCommand            = "command"
	MethodSubscriptionCancel = "subscription.cancel"
	MethodSessionInspect     = "session.inspect"
	// InspectIfRunningCapability is advertised by hosts whose session.inspect honours ifRunning,
	// so a client knows it may ask for details unasked without starting a dormant harness.
	InspectIfRunningCapability = "session.inspect.ifRunning"

	// Notifications to a client.
	NotifySessionsEvents     = "sessions.events"     // {sub, events}: changes to the list of sessions
	NotifySessionEvents      = "session.events"      // {sub, events}: changes inside one session
	NotifySubscriptionClosed = "subscription.closed" // {sub, reason}: resubscribe from the last sequence
)

// The scopes (peer.ScopeTerminal and peer.ScopeFiles) a command's arguments can need beyond
// the steer scope that reaches it.
const (
	ScopeTerminal = "terminal"
	ScopeFiles    = "files"
)

type subscriptions struct {
	mu   sync.Mutex
	subs map[string]subscription
}

// subscription is one open subscription and the connection it was opened on, which alone may
// cancel it.
type subscription struct {
	sub *Subscriber
	mux *channel.Mux
}

// Register adds the client API to a router.
func (s *Service) Register(r *rpc.Router) {
	s.registerWake(r)
	s.registerSchedules(r)
	s.registerFolders(r)
	subs := &subscriptions{subs: map[string]subscription{}}
	if s.Prepare != nil {
		r.Handle("session.worktreeDraft", rpc.Typed(func(c *rpc.Call, p *struct {
			SessionID string `json:"sessionId"`
		}) (any, error) {
			d, err := s.setupDraft(c.Ctx, p.SessionID)
			return d, WireError(err)
		}), false)
	}

	// follow sends a subscriber's events to the client until either side is done.
	follow := func(c *rpc.Call, id, method string, sub *Subscriber) {
		subs.mu.Lock()
		subs.subs[id] = subscription{sub: sub, mux: c.Mux}
		subs.mu.Unlock()
		mux := c.Mux
		c.After(func() {
			go func() {
				<-mux.Done() // the client's channel is gone
				sub.Close()
			}()
			go func() {
				defer func() {
					subs.mu.Lock()
					delete(subs.subs, id)
					subs.mu.Unlock()
				}()
				for e := range sub.C {
					batch := []Event{e}
				drain:
					for len(batch) < 64 {
						select {
						case more, ok := <-sub.C:
							if !ok {
								break drain
							}
							batch = append(batch, more)
						default:
							break drain
						}
					}
					if mux.Notify(method, map[string]any{"sub": id, "events": batch}) != nil {
						sub.Close()
						return
					}
				}
				if sub.Lost() {
					_ = mux.Notify(NotifySubscriptionClosed, map[string]any{"sub": id, "reason": "resume_required"})
				}
			}()
		})
	}

	r.Handle(MethodSessionsWatch, func(c *rpc.Call) (any, error) {
		sub, seq, sessions, err := s.Watch(c.Ctx)
		if err != nil {
			return nil, WireError(err)
		}
		if sessions == nil {
			sessions = []*Session{}
		}
		id := newID("sub")
		follow(c, id, NotifySessionsEvents, sub)
		return map[string]any{"sub": id, "seq": seq, "sessions": sessions}, nil
	}, false)

	r.Handle(MethodSessionSubscribe, rpc.Typed(func(c *rpc.Call, p *struct {
		SessionID string `json:"sessionId"`
		After     int64  `json:"after"`
	}) (any, error) {
		sub, snap, events, err := s.Subscribe(c.Ctx, p.SessionID, p.After)
		if err != nil {
			return nil, WireError(err)
		}
		id := newID("sub")
		follow(c, id, NotifySessionEvents, sub)
		if snap != nil {
			return map[string]any{"sub": id, "mode": "snapshot", "snapshot": snap}, nil
		}
		if events == nil {
			events = []Event{}
		}
		return map[string]any{"sub": id, "mode": "replay", "events": events}, nil
	}), false)

	r.Handle(MethodSubscriptionCancel, rpc.Typed(func(c *rpc.Call, p *struct {
		Sub string `json:"sub"`
	}) (any, error) {
		// Only the connection that opened a subscription may end it: another client that came
		// to know its id must not cut someone else's view short. The answer is the same either
		// way, so it does not tell whether such an id exists.
		subs.mu.Lock()
		open, ok := subs.subs[p.Sub]
		subs.mu.Unlock()
		if ok && open.mux == c.Mux {
			open.sub.Close()
		}
		return struct{}{}, nil
	}), false)

	r.Handle(MethodSessionPage, rpc.Typed(func(c *rpc.Call, p *struct {
		SessionID string `json:"sessionId"`
		Before    int    `json:"before"`
		Limit     int    `json:"limit"`
	}) (any, error) {
		page, err := s.Page(c.Ctx, p.SessionID, p.Before, p.Limit)
		return page, WireError(err)
	}), false)

	for method, full := range map[string]bool{MethodSessionRecent: false, MethodSessionRead: true} {
		r.Handle(method, rpc.Typed(func(c *rpc.Call, p *struct {
			SessionID string `json:"sessionId"`
			Limit     int    `json:"limit"`
		}) (any, error) {
			recent, err := s.Recent(c.Ctx, p.SessionID, p.Limit, full)
			return recent, WireError(err)
		}), false)
	}

	r.Handle(MethodSessionInspect, rpc.Typed(func(c *rpc.Call, p *struct {
		SessionID string `json:"sessionId"`
		// Start nothing to answer: a harness not running is reported from the store (Dormant).
		IfRunning bool `json:"ifRunning"`
	}) (any, error) {
		d, err := s.InspectIf(c.Ctx, p.SessionID, p.IfRunning)
		return d, WireError(err)
	}), false)

	r.Handle(MethodSessionMCPSignIn, rpc.Typed(func(c *rpc.Call, p *struct {
		SessionID string `json:"sessionId"`
		Server    string `json:"server"`
	}) (any, error) {
		in, err := s.SignInMCP(c.Ctx, p.SessionID, p.Server)
		return in, WireError(err)
	}), false)

	r.Handle(MethodSessionMCPReconnect, rpc.Typed(func(c *rpc.Call, p *struct {
		SessionID string `json:"sessionId"`
		Server    string `json:"server"`
	}) (any, error) {
		return struct{}{}, WireError(s.ReconnectMCP(c.Ctx, p.SessionID, p.Server))
	}), false)

	r.Handle(MethodCommand, rpc.Typed(func(c *rpc.Call, cmd *Command) (any, error) {
		// The command scope is steer, which covers talking to sessions. Running commands unasked
		// and reading files by path are what the terminal and files scopes are for.
		may := Allowed{FullAccess: c.Caller.Has(ScopeTerminal), Paths: c.Caller.Has(ScopeFiles)}
		// A command outlives the connection that sent it: a dropped client retries with the
		// same id and gets this result.
		seq, err := s.ExecuteAs(context.Background(), *cmd, may)
		if err != nil {
			return nil, WireError(err)
		}
		return map[string]int64{"seq": seq}, nil
	}), false)
}

// WireError gives a refusal the JSON-RPC code a client acts on.
func WireError(err error) error {
	var e *Error
	if err == nil || !errors.As(err, &e) {
		return err
	}
	code := map[string]int{"invalid": wire.CodeBadParams, "not_found": wire.CodeNotFound, "conflict": wire.CodeConflict, "forbidden": 403, "unavailable": 503}[e.Code]
	if code == 0 {
		code = wire.CodeAgentError
	}
	out := &wire.Error{Code: code, Message: e.Message}
	if e.Resolution != nil {
		out.Data = map[string]any{"resolution": e.Resolution}
	} else if e.Reason != "" {
		out.Data = map[string]any{"reason": e.Reason}
	}
	return out
}

// Close ends every harness process and closes the store. Sessions stay recorded.
func (s *Service) Close() error {
	s.closing.Store(true)
	s.mu.Lock()
	lives := make([]*live, 0, len(s.live))
	for _, l := range s.live {
		lives = append(lives, l)
	}
	s.mu.Unlock()
	for _, l := range lives {
		l.mu.Lock()
		if l.cancelSetup != nil {
			l.cancelSetup()
		}
		if l.rt != nil {
			_ = l.rt.Close()
			l.rt = nil
		}
		l.mu.Unlock()
	}
	s.setupWorkers.Wait()
	return s.store.Close()
}
