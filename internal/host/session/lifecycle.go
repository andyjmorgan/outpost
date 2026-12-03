package session

import (
	"context"
	"encoding/json"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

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
			if e.Type == EventSessionRemoved {
				delete(states, e.SessionID)
				continue
			}
			var next lifecycleState
			if json.Unmarshal(e.Entity, &next) != nil {
				continue
			}
			previous := states[e.SessionID]
			states[e.SessionID] = next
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
