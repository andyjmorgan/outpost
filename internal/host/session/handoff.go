package session

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

//go:embed skills/outpost-handoff/SKILL.md
var handoffSkill string

const handoffToken = "/handoff"

func handoffRequested(text string) bool {
	fields := strings.Fields(text)
	return len(fields) > 0 && fields[0] == handoffToken
}

func (s *Service) MigrationEnabled() bool {
	return s.AgentMigration != nil && s.AgentMigration()
}

func (s *Service) offersHandoff(sess *Session) bool {
	// Pi's RPC adapter cannot attach the local MCP server.
	return s.MigrationEnabled() && sess.Agent == nil && sess.Harness != HarnessPi && s.LocalMCP != nil && len(s.LocalMCP()) > 0
}

// Handoff is called only for the process attributed by outpost-local. Keep the
// source active until its tool result and final response have been recorded.
func (s *Service) Handoff(ctx context.Context, id string, send func(wire.Session, func() error) error) error {
	l := s.session(id)
	l.mu.Lock()
	sess, err := s.store.Session(ctx, id)
	if err == nil && (sess == nil || sess.Agent != nil || sess.ActiveTurnID == nil || sess.ArchivedAt != nil || sess.Preparation != nil) {
		err = errf("conflict", "handoff requires a running ordinary session")
	}
	if err == nil && (l.handoffTurn != "" || l.handoffBusy) {
		err = errf("conflict", "a handoff is already in progress")
	}
	if err == nil {
		err = s.checkHandoff(ctx, sess, *sess.ActiveTurnID)
	}
	if err != nil {
		l.mu.Unlock()
		return err
	}
	turn := *sess.ActiveTurnID
	l.handoffBusy = true
	l.mu.Unlock()

	// Git operations and the remote start may take minutes. Never block a
	// message, cancellation or approval while the other machine is working.
	check := func() error {
		current, err := s.store.Session(ctx, id)
		if err != nil {
			return err
		}
		if current == nil || current.ActiveTurnID == nil || *current.ActiveTurnID != turn {
			return errf("conflict", "the source turn changed during the handoff")
		}
		return s.checkHandoff(ctx, current, turn)
	}
	err = send(sess.Wire(), func() error {
		l.mu.Lock()
		defer l.mu.Unlock()
		return check()
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.handoffBusy = false
	if err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	l.handoffTurn = turn
	return nil
}

// Check both before starting and under the archive lock. A new steer, queued
// instruction, timer or task always wins over automatic completion.
func (s *Service) checkHandoff(ctx context.Context, sess *Session, turn string) error {
	m, err := s.store.TurnMessage(ctx, turn)
	if err != nil {
		return err
	}
	if !s.MigrationEnabled() {
		return errf("conflict", "turn on Agent migration in Preferences → Labs first")
	}
	var msg struct{ Text string }
	if m == nil || m.SessionID != sess.ID || json.Unmarshal(m.Body, &msg) != nil || !handoffRequested(msg.Text) {
		return errf("conflict", "start the handoff with /handoff followed by the destination machine")
	}
	var changed bool
	err = s.store.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM items WHERE session_id=? AND ordinal>? AND json_extract(payload,'$.type')='user_message') OR
		EXISTS (SELECT 1 FROM turns WHERE session_id=? AND status='queued') OR
		EXISTS (SELECT 1 FROM agent_pending_wakes WHERE session_id=?)`, sess.ID, m.Ordinal, sess.ID, sess.ID).Scan(&changed)
	if err != nil {
		return err
	}
	if changed || sess.PendingRequest != nil || len(sess.BackgroundTasks) > 0 || sess.Reminder != nil {
		return errf("conflict", "the source has new messages, pending work or timers; keep it open")
	}
	return nil
}

func (s *Service) completeHandoff(id, turn string) {
	_, err := s.Execute(context.Background(), Command{ID: newID("cmd"), SessionID: id, Op: "session.archive", handoffTurn: turn})
	if err != nil {
		s.Logf("session %s: keeping handoff source open: %v", id, err)
	}
}
