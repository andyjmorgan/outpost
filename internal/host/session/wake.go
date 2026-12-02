package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const wakeMessage = "Scheduled wake from Outpost. Check the latest assignment and any newer instructions in this chat. Continue only if there is work remaining."

// SetWake replaces the named chat's next wake. The cloud gets an independent
// opaque timer first. If the local write fails, the old timer remains usable
// and the machine discards the unrecognised delivery of the new one.
func (s *Service) SetWake(ctx context.Context, id string, at *time.Time, caller string) error {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.ChangeWake == nil {
		return errf("unavailable", "this machine has no wake scheduler")
	}
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil {
		return errf("not_found", "choose a named agent's permanent session")
	}
	var previous, stamp, grant string
	err = s.store.db.QueryRowContext(ctx, "SELECT token,due_at,caller FROM agent_wakes WHERE session_id=?", id).Scan(&previous, &stamp, &grant)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if at == nil {
		if previous == "" {
			return nil
		}
		if _, err := s.store.db.ExecContext(ctx, "DELETE FROM agent_wakes WHERE token=?", previous); err != nil {
			return err
		}
	} else {
		if caller == grant && stamp == ts(*at) {
			return nil
		}
		if !at.After(time.Now()) {
			return errf("invalid", "choose a wake time in the future")
		}
		token := wire.NewUUID()
		if err := s.ChangeWake(ctx, token, at); err != nil {
			return err
		}
		_, err = s.store.db.ExecContext(ctx, `INSERT INTO agent_wakes(session_id,token,due_at,caller) VALUES(?,?,?,?)
			ON CONFLICT(session_id) DO UPDATE SET token=excluded.token,due_at=excluded.due_at,caller=excluded.caller`, id, token, ts(*at), caller)
		if err != nil {
			return err
		}
	}
	if previous != "" {
		_ = s.ChangeWake(ctx, previous, nil)
	}
	return nil
}

// DeliverWake consumes the device's permit in the same commit as the queued
// turn. A replay, cancelled timer, or an arbitrary ID from the relay does nothing.
func (s *Service) DeliverWake(ctx context.Context, token string) error {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	var id, stamp, caller string
	err := s.store.db.QueryRowContext(ctx, "SELECT session_id,due_at,caller FROM agent_wakes WHERE token=?", token).Scan(&id, &stamp, &caller)
	if errors.Is(err, sql.ErrNoRows) {
		return s.deliverSchedule(ctx, token)
	}
	if err != nil {
		return err
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return err
	}
	if time.Now().Before(at) {
		return errors.New("wake is not due")
	}
	if caller != "" && (s.CanWake == nil || !s.CanWake(caller)) {
		_, err = s.store.db.ExecContext(ctx, "DELETE FROM agent_wakes WHERE token=?", token)
		return err
	}
	return s.queueScheduled(ctx, id, wakeMessage, Write{ConsumeWake: token})
}

func (s *Service) queueScheduled(ctx context.Context, id, text string, w Write) error {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil {
		return errf("not_found", "named session missing")
	}
	if err := l.load(ctx, s.store, id); err != nil {
		return err
	}
	after, err := s.planSend(ctx, l, sess, &w, TurnInput{Text: text, Scheduled: true}, "queue")
	if err == nil {
		_, err = s.commit(ctx, w)
	}
	if err != nil {
		l.loaded = false
		return err
	}
	for _, f := range after {
		l.effects.push(f)
	}
	return nil
}

func (s *Service) registerWake(r *rpc.Router) {
	r.Handle(wire.MethodAgentsSetWake, rpc.Typed(func(c *rpc.Call, p *wire.AgentsSetWakeParams) (any, error) {
		at, err := paramTime(c.Method, p.At)
		if err != nil {
			return nil, err
		}
		if (at == nil) != wire.Val(p.Cancel, false) {
			return nil, wire.Errorf(wire.CodeBadParams, "pass a wake time or cancel")
		}
		caller := ""
		if c.Caller.Delegated {
			caller = c.Caller.ClientID
			if caller == "" {
				return nil, wire.Errorf(403, "a wake needs the Outpost MCP key")
			}
		}
		if err := s.SetWake(c.Ctx, p.SessionID, at, caller); err != nil {
			return nil, WireError(err)
		}
		return wire.AgentsSetWakeResult{At: wire.TimePtr(at)}, nil
	}), false)
}

// paramTime reads a date-time param as encoding/json reads a time.Time, refusing what it refuses
// with the message rpc.Typed gives.
func paramTime(method string, s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	quoted, _ := json.Marshal(*s)
	var t time.Time
	if err := t.UnmarshalJSON(quoted); err != nil {
		return nil, wire.Errorf(wire.CodeBadParams, "invalid params for %s: %v", method, err)
	}
	return &t, nil
}
