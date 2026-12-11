package session

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// LifecycleClearedCapability is advertised by hosts that report when a pending request is
// answered or goes away (attention "cleared"), so the relay can take its alert back.
const LifecycleClearedCapability = "host.lifecycle.cleared"

type lifecycleState struct {
	Status         string
	ActiveTurnID   *string
	PendingRequest *PendingRef
}

// PendingPushRequest uses the committed pending request for a generic "needs your attention" ping.
// Without a current request the link still opens the sending conversation.
func (s *Service) PendingPushRequest(ctx context.Context, sessionID string) *string {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil || sess.PendingRequest == nil || !wire.IsOpaqueRequestID(sess.PendingRequest.ID) {
		return nil
	}
	return &sess.PendingRequest.ID
}

// PushSender is who a phone alert about a session says sent it: a named agent's name and its
// icon when that is an https URL, or for any other session the harness's name and no icon
// (the phone draws a generic one). Session titles are the person's own words and never go.
// Empty when the session is not found.
func (s *Service) PushSender(ctx context.Context, sessionID string) (name, icon string) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil {
		return "", ""
	}
	if sess.Agent == nil {
		return wire.PushAgentName(harnessLabel(sess.Harness)), ""
	}
	name = wire.PushAgentName(wire.Val(sess.Title, ""))
	if name == "" {
		name = wire.PushAgentName(harnessLabel(sess.Harness))
	}
	if url := strings.TrimSpace(sess.Agent.IconURL); wire.PushIconURL(url) {
		icon = url
	}
	return name, icon
}

// WatchLifecycle takes the current state as its baseline. Reconnecting, editing
// a waiting session, or re-subscribing after falling behind must not replay old alerts.
func (s *Service) WatchLifecycle(ctx context.Context, send func(wire.HostLifecycleParams)) {
	for ctx.Err() == nil {
		sub, head, sessions, err := s.Watch(ctx)
		if err != nil {
			return
		}
		states := make(map[string]lifecycleState, len(sessions))
		for _, sess := range sessions {
			states[sess.ID] = lifecycleState{sess.Status, sess.ActiveTurnID, sess.PendingRequest}
		}
		s.followLifecycle(ctx, sub, head, states, send)
		sub.Close()
	}
}

func (s *Service) followLifecycle(ctx context.Context, sub *Subscriber, head int64, states map[string]lifecycleState, send func(wire.HostLifecycleParams)) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, open := <-sub.C:
			if !open {
				return
			}
			if e.Seq <= head {
				continue
			}
			// cleared says the request the session was waiting on needs nobody any more.
			cleared := func(was *PendingRef) {
				if was != nil && wire.IsOpaqueSessionID(e.SessionID) && wire.IsOpaqueRequestID(was.ID) {
					send(wire.HostLifecycleParams{V: 1, Seq: e.Seq, At: wire.Time(e.At), Attention: wire.AttentionCleared,
						SessionID: &e.SessionID, RequestID: &was.ID})
				}
			}
			if e.Type == EventSessionRemoved {
				cleared(states[e.SessionID].PendingRequest)
				delete(states, e.SessionID)
				continue
			}
			var next lifecycleState
			if json.Unmarshal(e.Entity, &next) != nil {
				continue
			}
			previous := states[e.SessionID]
			states[e.SessionID] = next
			// Before word of what the session needs now: a new request may follow the old at once.
			if was := previous.PendingRequest; was != nil && (next.PendingRequest == nil || next.PendingRequest.ID != was.ID) {
				cleared(was)
			}
			kind := s.attention(ctx, previous, next)
			if kind == "" {
				continue
			}
			p := wire.HostLifecycleParams{V: 1, Seq: e.Seq, At: wire.Time(e.At), Attention: kind}
			if wire.IsOpaqueSessionID(e.SessionID) {
				p.SessionID = &e.SessionID
				if req := next.PendingRequest; req != nil && wire.IsOpaqueRequestID(req.ID) {
					p.RequestID = &req.ID
				}
			}
			send(p)
		}
	}
}

func (s *Service) attention(ctx context.Context, prev, next lifecycleState) wire.Attention {
	if req := next.PendingRequest; req != nil {
		if prev.PendingRequest != nil && req.ID == prev.PendingRequest.ID {
			return ""
		}
		switch req.Kind {
		case "command", "file_change", "tool", "plan":
			return wire.AttentionApproval
		default:
			return wire.AttentionQuestion
		}
	}
	if next.Status == StatusFailed && prev.Status != StatusFailed {
		return wire.AttentionFailed
	}
	if next.Status == StatusIdle && next.ActiveTurnID == nil && prev.ActiveTurnID != nil {
		turn, err := s.store.Turn(ctx, *prev.ActiveTurnID)
		if err == nil && turn != nil && turn.Status == TurnCompleted {
			return wire.AttentionCompleted
		}
	}
	return ""
}
