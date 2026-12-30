package session

import (
	"context"
	"errors"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// InspectIfRunningCapability is advertised by hosts whose session.inspect honours ifRunning,
// so a client knows it may ask for details unasked without starting a dormant harness.
const InspectIfRunningCapability = "session.inspect.ifRunning"

// SubagentControlCapability advertises commands addressed to a stored child card.
const SubagentControlCapability = "session.subagent.control"

// SubagentRouteCapability advertises subagent.send's route: mail for a working native Codex
// child, and a request to the parent for an agent no client can message itself.
const SubagentRouteCapability = "session.subagent.route"

// The scopes (peer.ScopeSteer, peer.ScopeTerminal and peer.ScopeFiles) handlers check on
// callers beyond method routing, including ScopeSteer before a view call may start a process.
const (
	ScopeSteer    = "steer"
	ScopeTerminal = "terminal"
	ScopeFiles    = "files"
)

type subscriptions struct {
	mu    sync.Mutex
	subs  map[string]subscription
	inbox map[string]inboxSubEntry
}

// subscription is one open subscription and the connection it was opened on, which alone may
// cancel it.
type subscription struct {
	sub *Subscriber
	mux *channel.Mux
}

type inboxSubEntry struct {
	sub *inboxSubscriber
	mux *channel.Mux
}

// Register adds the client API to a router.
func (s *Service) Register(r *rpc.Router) {
	s.registerWake(r)
	s.registerSchedules(r)
	r.Handle(wire.MethodAgentsSetFavorite, rpc.Typed(func(c *rpc.Call, p *wire.AgentsSetFavoriteParams) (any, error) {
		if err := s.setFavorite(c.Ctx, p.SessionID, p.Action); err != nil {
			return nil, WireError(err)
		}
		return wire.EmptyResult{}, nil
	}), false)
	s.registerFolders(r)
	s.registerImport(r)
	s.registerTidy(r)
	s.registerQuestions(r)
	subs := &subscriptions{subs: map[string]subscription{}, inbox: map[string]inboxSubEntry{}}
	if s.Prepare != nil {
		r.Handle(wire.MethodSessionWorktreeDraft, rpc.Typed(func(c *rpc.Call, p *wire.SessionIDParams) (any, error) {
			d, err := s.setupDraft(c.Ctx, p.SessionID)
			if err != nil {
				return nil, WireError(err)
			}
			return d.wire(), nil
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
					if mux.Notify(method, wire.SessionEventsParams{Events: wire.Each(batch, Event.wire), Sub: id}) != nil {
						sub.Close()
						return
					}
				}
				if sub.Lost() {
					_ = mux.Notify(wire.MethodSubscriptionClosed, wire.SubscriptionClosedParams{Reason: "resume_required", Sub: id})
				}
			}()
		})
	}

	r.Handle(wire.MethodSessionsWatch, func(c *rpc.Call) (any, error) {
		sub, seq, sessions, err := s.Watch(c.Ctx)
		if err != nil {
			return nil, WireError(err)
		}
		if sessions == nil {
			sessions = []*Session{}
		}
		id := newID("sub")
		follow(c, id, wire.MethodSessionsEvents, sub)
		return wire.SessionsWatchResult{Seq: seq, Sessions: wire.Each(sessions, (*Session).Wire), Sub: id}, nil
	}, false)

	r.Handle(wire.MethodSessionSubscribe, rpc.Typed(func(c *rpc.Call, p *wire.SessionSubscribeParams) (any, error) {
		sub, snap, events, err := s.Subscribe(c.Ctx, p.SessionID, wire.Val(p.After, 0))
		if err != nil {
			return nil, WireError(err)
		}
		id := newID("sub")
		follow(c, id, wire.MethodSessionEvents, sub)
		if snap != nil {
			return wire.SessionSubscribeResult{Mode: wire.ModeSnapshot, Snapshot: snap.wire(), Sub: id}, nil
		}
		if events == nil {
			events = []Event{}
		}
		return wire.SessionSubscribeResult{Events: wire.Each(events, Event.wire), Mode: wire.ModeReplay, Sub: id}, nil
	}), false)

	r.Handle(wire.MethodInboxWatch, func(c *rpc.Call) (any, error) {
		sub, notes, questions, err := s.WatchInbox(c.Ctx)
		if err != nil {
			return nil, WireError(err)
		}
		id := newID("isub")
		subs.mu.Lock()
		subs.inbox[id] = inboxSubEntry{sub: sub, mux: c.Mux}
		subs.mu.Unlock()
		mux := c.Mux
		c.After(func() {
			go func() {
				<-mux.Done()
				s.inbox.unsubscribe(sub)
			}()
			go func() {
				defer func() {
					subs.mu.Lock()
					delete(subs.inbox, id)
					subs.mu.Unlock()
				}()
				for e := range sub.C {
					batch := []InboxEvent{e}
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
					if mux.Notify(wire.MethodInboxEvents, wire.InboxEventsParams{Events: wire.Each(batch, InboxEvent.wire), Sub: id}) != nil {
						s.inbox.unsubscribe(sub)
						return
					}
				}
				if sub.Lost() {
					_ = mux.Notify(wire.MethodSubscriptionClosed, wire.SubscriptionClosedParams{Reason: "resume_required", Sub: id})
				}
			}()
		})
		return wire.InboxWatchResult{Notes: wire.Each(notes, InboxNote.wire), Questions: wire.Each(questions, InboxQuestion.wireCard), Sub: id}, nil
	}, false)

	r.Handle(wire.MethodInboxMarkSession, rpc.Typed(func(c *rpc.Call, p *wire.InboxMarkSessionParams) (any, error) {
		if err := s.MarkSessionUnread(c.Ctx, wire.Val(p.SessionID, ""), p.Unread, p.UpToSeq); err != nil {
			return nil, WireError(err)
		}
		return wire.EmptyResult{}, nil
	}), false)

	r.Handle(wire.MethodInboxUpdateNote, rpc.Typed(func(c *rpc.Call, p *wire.InboxUpdateNoteParams) (any, error) {
		if err := s.UpdateInboxNote(c.Ctx, wire.Val(p.ID, ""), p.Action); err != nil {
			return nil, WireError(err)
		}
		return wire.EmptyResult{}, nil
	}), false)

	r.Handle(wire.MethodSubscriptionCancel, rpc.Typed(func(c *rpc.Call, p *wire.SubscriptionCancelParams) (any, error) {
		// Only the connection that opened a subscription may end it: another client that came
		// to know its id must not cut someone else's view short. The answer is the same either
		// way, so it does not tell whether such an id exists.
		subs.mu.Lock()
		open, ok := subs.subs[p.Sub]
		iopen, iok := subs.inbox[p.Sub]
		subs.mu.Unlock()
		if ok && open.mux == c.Mux {
			open.sub.Close()
		}
		if iok && iopen.mux == c.Mux {
			s.inbox.unsubscribe(iopen.sub)
		}
		return wire.EmptyResult{}, nil
	}), false)

	r.Handle(wire.MethodSessionPage, rpc.Typed(func(c *rpc.Call, p *wire.SessionPageParams) (any, error) {
		page, err := s.Page(c.Ctx, p.SessionID, int(p.Before), int(wire.Val(p.Limit, 0)))
		if err != nil {
			return nil, WireError(err)
		}
		return page.wire(), nil
	}), false)

	for method, full := range map[string]bool{wire.MethodSessionRecent: false, wire.MethodSessionRead: true} {
		r.Handle(method, rpc.Typed(func(c *rpc.Call, p *wire.SessionRecentParams) (any, error) {
			recent, err := s.Recent(c.Ctx, p.SessionID, int(wire.Val(p.Limit, 0)), full)
			if err != nil {
				return nil, WireError(err)
			}
			return recent.wire(), nil
		}), false)
	}

	r.Handle(wire.MethodSessionCommands, rpc.Typed(func(c *rpc.Call, p *wire.SessionIDParams) (any, error) {
		list, err := s.composerCommands(c.Ctx, p.SessionID)
		if err != nil {
			return nil, WireError(err)
		}
		return wire.SessionCommandsResult{Commands: list}, nil
	}), false)

	r.Handle(wire.MethodSessionInspect, rpc.Typed(func(c *rpc.Call, p *wire.SessionInspectParams) (any, error) {
		// With ifRunning, start nothing to answer: a harness not running is reported from the
		// store (Dormant). A caller who may only look is always answered that way: starting a
		// session's CLI, in its folder, is steering it, and a view key (another of the owner's
		// machines at View, say) could otherwise start one for every session on record.
		ifRunning := wire.Val(p.IfRunning, false) || !c.Caller.Has(ScopeSteer)
		d, err := s.InspectIf(c.Ctx, p.SessionID, ifRunning)
		if err != nil {
			return nil, WireError(err)
		}
		return d.wire(), nil
	}), false)

	r.Handle(wire.MethodSessionTaskOutput, rpc.Typed(func(c *rpc.Call, p *wire.SessionTaskOutputParams) (any, error) {
		out, err := s.TaskOutput(c.Ctx, p.SessionID, p.TaskID)
		if err != nil {
			return nil, WireError(err)
		}
		return wire.SessionTaskOutput{Text: out.Text, Truncated: out.Truncated, Status: wire.BackgroundTaskStatus(out.Status)}, nil
	}), false)

	r.Handle(wire.MethodSessionMcpSignIn, rpc.Typed(func(c *rpc.Call, p *wire.SessionMCPServerParams) (any, error) {
		in, err := s.SignInMCP(c.Ctx, p.SessionID, p.Server)
		if err != nil {
			return nil, WireError(err)
		}
		return wire.SessionMCPSignInResult{URL: in.URL, Callback: in.Callback}, nil
	}), false)

	r.Handle(wire.MethodSessionMcpReconnect, rpc.Typed(func(c *rpc.Call, p *wire.SessionMCPServerParams) (any, error) {
		if err := s.ReconnectMCP(c.Ctx, p.SessionID, p.Server); err != nil {
			return nil, WireError(err)
		}
		return wire.EmptyResult{}, nil
	}), false)

	r.Handle(wire.MethodSessionMcpAppView, rpc.Typed(func(c *rpc.Call, p *wire.SessionMCPAppViewParams) (any, error) {
		v, err := s.MCPAppView(c.Ctx, p.SessionID, p.Server, p.URI)
		if err != nil {
			return nil, WireError(err)
		}
		return v, nil
	}), false)

	r.Handle(wire.MethodSessionMcpAppCall, rpc.Typed(func(c *rpc.Call, p *wire.SessionMCPAppCallParams) (any, error) {
		res, err := s.CallMCPAppTool(c.Ctx, p.SessionID, p.Server, p.Tool, p.Arguments)
		if err != nil {
			return nil, WireError(err)
		}
		return res, nil
	}), false)

	r.Handle(wire.MethodCommand, rpc.Typed(func(c *rpc.Call, p *wire.Command) (any, error) {
		// The command scope is steer, which covers talking to sessions. Running commands unasked
		// and reading files by path are what the terminal and files scopes are for.
		may := Allowed{FullAccess: c.Caller.Has(ScopeTerminal), Paths: c.Caller.Has(ScopeFiles), ClientID: c.Caller.ClientID, ClientName: clipTitle(c.Caller.Name)}
		switch {
		case c.Caller.Delegated:
			if may.Delegate = clipTitle(c.Caller.Name); may.Delegate == "" {
				may.Delegate = "a delegated key"
			}
		case c.Caller.Kind == rpc.CallerLocal, c.Caller.Kind == rpc.CallerSibling:
			// A named agent, on this machine or another of the owner's, through the on-device
			// MCP server (mcptools.LocalName).
			may.Delegate, may.Agent = "outpost-local", true
			// Which agent: this machine's own attribution of the process that asked, or, from
			// another of the owner's machines, what that machine's agent says of its own.
			may.AgentDevice, may.AgentSession = c.Caller.Device, c.Caller.SessionID
			if from := wire.Val(p.CallerSession, ""); c.Caller.Kind == rpc.CallerSibling && wire.IsOpaqueSessionID(from) {
				may.AgentSession = from
			}
		}
		// A command outlives the connection that sent it: a dropped client retries with the
		// same id and gets this result.
		cmd := Command{ID: p.ID, SessionID: wire.Val(p.SessionID, ""), Op: p.Op, Args: p.Args}
		seq, err := s.ExecuteAs(context.Background(), cmd, may)
		if err != nil {
			return nil, WireError(err)
		}
		return wire.CommandResult{Seq: seq}, nil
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
		out.Data = map[string]any{"resolution": e.Resolution.wire()}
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
	s.stopTidy()
	return s.store.Close()
}
