package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// wakeNotice opens every wake's turn, so the agent can tell an Outpost wake from a person.
const wakeNotice = "<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>"

// wakeMessage follows the notice when the wake carries no message of its own.
const wakeMessage = "Scheduled wake from Outpost. Check the latest assignment and any newer instructions in this chat. Continue only if there is work remaining."

const (
	// MaxWakeMessage is the longest message a wake may carry, in bytes.
	MaxWakeMessage = 4 << 10
	// maxWakes is how many wakes one agent may have pending.
	maxWakes = 32
)

// wakeText is what a wake queues: the notice, a blank line and the message, taken as plain text.
func wakeText(message string) string {
	if strings.TrimSpace(message) == "" {
		message = wakeMessage
	}
	return wakeNotice + "\n\n" + message
}

// Wake is one pending wake of a named agent. Its cloud timer token stays on the machine.
type Wake struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Message string    `json:"message,omitempty"`
}

func (s *Service) wakeTarget(ctx context.Context, id string, caller rpc.Caller) (*Session, error) {
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errf("not_found", "choose a named agent's permanent session")
	}
	if sess.Agent != nil {
		return sess, nil
	}
	if caller.Kind != rpc.CallerLocal {
		return nil, errf("not_found", "choose a named agent's permanent session")
	}
	if !caller.Has(ScopeSteer) {
		return nil, errf("forbidden", `managing wakes needs the "steer" scope`)
	}
	if caller.Device == "" || caller.SessionID == "" {
		return nil, errf("forbidden", "cannot verify the calling session for a local wake")
	}
	if caller.SessionID != id {
		return nil, errf("forbidden", "an ordinary session can only manage its own wakes")
	}
	if sess.Preparation != nil {
		return nil, errf("conflict", "finish worktree setup before managing wakes")
	}
	if sess.ArchivedAt != nil {
		return nil, errf("conflict", "this session is complete; reopen it before managing wakes")
	}
	return sess, nil
}

// AddWake adds a wake to the named chat. The cloud gets an independent opaque timer first; if
// the local write fails, the timer is withdrawn, and a delivery of it would find nothing anyway.
// Asking again for the same time and message under the same grant returns the wake already there.
func (s *Service) AddWake(ctx context.Context, id string, at time.Time, message, caller string) (Wake, error) {
	return s.addWake(ctx, id, at, message, caller, rpc.Caller{})
}

func (s *Service) addWake(ctx context.Context, id string, at time.Time, message, callerStr string, caller rpc.Caller) (Wake, error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.ChangeWake == nil {
		return Wake{}, errNoScheduler
	}
	l := s.session(id)
	l.mu.Lock()
	if target, err := s.wakeTarget(ctx, id, caller); err != nil {
		l.mu.Unlock()
		return Wake{}, err
	} else if target.Agent != nil && target.Agent.PendingTimers {
		l.mu.Unlock()
		return Wake{}, errf("conflict", "restore or discard the imported timers before adding wakes")
	}
	if len(message) > MaxWakeMessage || !utf8.ValidString(message) {
		l.mu.Unlock()
		return Wake{}, errf("invalid", "a wake message is plain text of at most 4 KiB")
	}
	pending, err := s.store.wakes(ctx, id)
	if err != nil {
		l.mu.Unlock()
		return Wake{}, err
	}
	var same string
	err = s.store.db.QueryRowContext(ctx, "SELECT id FROM agent_pending_wakes WHERE session_id=? AND due_at=? AND message=? AND caller=?", id, ts(at), message, callerStr).Scan(&same)
	if err == nil {
		l.mu.Unlock()
		return Wake{ID: same, At: at.UTC(), Message: message}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		l.mu.Unlock()
		return Wake{}, err
	}
	if !at.After(time.Now()) {
		l.mu.Unlock()
		return Wake{}, errf("invalid", "choose a wake time in the future")
	}
	if len(pending) >= maxWakes {
		l.mu.Unlock()
		return Wake{}, errf("invalid", "this agent already has 32 pending wakes; cancel one first")
	}
	l.mu.Unlock()
	w := Wake{ID: wire.NewUUID(), At: at.UTC(), Message: message}
	token := wire.NewUUID()
	if err := s.ChangeWake(ctx, token, &at); err != nil {
		return Wake{}, err
	}
	l.mu.Lock()
	if _, err := s.wakeTarget(ctx, id, caller); err != nil {
		l.mu.Unlock()
		s.withdraw(ctx, token)
		return Wake{}, err
	}
	if _, err = s.store.db.ExecContext(ctx, "INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES(?,?,?,?,?,?)",
		w.ID, id, token, ts(at), callerStr, message); err != nil {
		l.mu.Unlock()
		s.withdraw(ctx, token)
		return Wake{}, err
	}
	l.mu.Unlock()
	return w, nil
}

// CancelWakes removes one pending wake by its ID, or every one when wakeID is empty, and
// withdraws their cloud timers. It returns how many it removed.
func (s *Service) CancelWakes(ctx context.Context, id, wakeID string) (int, error) {
	return s.cancelWakes(ctx, id, wakeID, rpc.Caller{})
}

func (s *Service) cancelWakes(ctx context.Context, id, wakeID string, caller rpc.Caller) (int, error) {
	var tokens []string
	defer func() { s.withdraw(ctx, tokens...) }()
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := s.wakeTarget(ctx, id, caller); err != nil {
		return 0, err
	}
	query, args := "SELECT token FROM agent_pending_wakes WHERE session_id=?", []any{id}
	if wakeID != "" {
		query, args = query+" AND id=?", append(args, wakeID)
	}
	found, err := s.store.strings(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	if wakeID != "" && len(found) == 0 {
		return 0, errf("not_found", "no pending wake has that id; it may have run already")
	}
	if len(found) == 0 {
		return 0, nil
	}
	del, args := "DELETE FROM agent_pending_wakes WHERE session_id=?", []any{id}
	if wakeID != "" {
		del, args = del+" AND id=?", append(args, wakeID)
	}
	if _, err := s.store.db.ExecContext(ctx, del, args...); err != nil {
		return 0, err
	}
	tokens = found
	return len(found), nil
}

// wakes lists a named chat's pending wakes, soonest first.
func (s *Store) wakes(ctx context.Context, id string) ([]Wake, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,due_at,message FROM agent_pending_wakes WHERE session_id=? ORDER BY due_at,id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Wake{}
	for rows.Next() {
		var w Wake
		var stamp string
		if err := rows.Scan(&w.ID, &stamp, &w.Message); err != nil {
			return nil, err
		}
		if w.At, err = time.Parse(time.RFC3339Nano, stamp); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) strings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeliverWake consumes the device's permit in the same commit as the queued
// turn. A replay, cancelled timer, or an arbitrary ID from the relay does nothing.
func (s *Service) DeliverWake(ctx context.Context, token string) error {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	var named int
	if err := s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM named_schedules WHERE token=?", token).Scan(&named); err != nil {
		return err
	}
	if named > 0 {
		// Reordered relay notifications still admit recurring work by due time and stable ID.
		tokens, err := s.store.strings(ctx, "SELECT token FROM named_schedules WHERE due_at<>'' AND due_at<=? ORDER BY due_at,id", ts(time.Now()))
		if err != nil {
			return err
		}
		var admissionErrors []error
		for _, due := range tokens {
			if _, err := s.deliverNamedSchedule(ctx, due); err != nil {
				// A disconnected grant or invalid definition cannot starve unrelated schedules.
				admissionErrors = append(admissionErrors, err)
			}
		}
		if len(tokens) == 0 {
			return errors.New("schedule is not due")
		}
		return errors.Join(admissionErrors...)
	}
	if ok, err := s.deliverReminder(ctx, token); ok {
		return err
	}
	if ok, err := s.deliverQuestionTimer(ctx, token); ok {
		return err
	}
	var id, stamp, caller, message string
	err := s.store.db.QueryRowContext(ctx, "SELECT session_id,due_at,caller,message FROM agent_pending_wakes WHERE token=?", token).Scan(&id, &stamp, &caller, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return s.deliverSchedule(ctx, token)
	}
	if err != nil {
		return err
	}
	if _, err := dueAt(stamp, "wake"); err != nil {
		return err
	}
	// The grant that set the wake must still allow steering when it fires.
	if caller != "" && (s.CanWake == nil || !s.CanWake(caller)) {
		_, err = s.store.db.ExecContext(ctx, "DELETE FROM agent_pending_wakes WHERE token=?", token)
		return err
	}
	return s.queueScheduledFor(ctx, id, wakeText(message), Write{ConsumeWake: token}, caller, "")
}

// migrateWakes moves wakes kept by earlier versions into agent_pending_wakes: the single wake
// each agent could have, and one-time schedules, which become wakes carrying their task. Their
// cloud timer tokens are kept, so timers already registered still deliver them.
func migrateWakes(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type row struct{ session, token, caller, due, message string }
	var moved []row
	var legacy int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='agent_wakes'").Scan(&legacy); err != nil {
		return err
	}
	if legacy > 0 {
		rows, err := tx.QueryContext(ctx, "SELECT session_id,token,due_at,caller FROM agent_wakes")
		if err != nil {
			return err
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.session, &r.token, &r.due, &r.caller); err != nil {
				rows.Close()
				return err
			}
			moved = append(moved, r)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT session_id,token,caller,definition,due_at FROM agent_schedules")
	if err != nil {
		return err
	}
	var onceTokens []string
	for rows.Next() {
		var r row
		var definition []byte
		if err := rows.Scan(&r.session, &r.token, &r.caller, &definition, &r.due); err != nil {
			rows.Close()
			return err
		}
		var a AgentSchedule
		if json.Unmarshal(definition, &a) == nil && a.Kind == "once" {
			r.message = a.Task
			moved = append(moved, r)
			onceTokens = append(onceTokens, r.token)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if legacy == 0 && len(moved) == 0 {
		return nil
	}
	for _, r := range moved {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES(?,?,?,?,?,?)",
			wire.NewUUID(), r.session, r.token, r.due, r.caller, r.message); err != nil {
			return err
		}
	}
	for _, token := range onceTokens {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_schedules WHERE token=?", token); err != nil {
			return err
		}
	}
	if legacy > 0 {
		if _, err := tx.ExecContext(ctx, "DROP TABLE agent_wakes"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) queueScheduled(ctx context.Context, id, text string, w Write) error {
	return s.queueScheduledFor(ctx, id, text, w, "", "")
}

// queueScheduledFor queues a scheduled turn. messageID names its message; empty makes a new one.
func (s *Service) queueScheduledFor(ctx context.Context, id, text string, w Write, caller, messageID string) error {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil {
		if w.ConsumeWake != "" {
			_, err := s.commit(ctx, Write{ConsumeWake: w.ConsumeWake})
			return err
		}
		return errf("not_found", "named session missing")
	}
	if w.schedule != nil && sess.Agent == nil {
		return errf("not_found", "named session missing")
	}
	// Ordinary sessions may only be woken by a local caller on this machine, never silently
	// reopened once archived, and never woken while a worktree draft is unfinished.
	if sess.Agent == nil && w.ConsumeWake != "" && rpc.ParseStored(caller).Kind != rpc.CallerLocal {
		_, err := s.commit(ctx, Write{ConsumeWake: w.ConsumeWake})
		return err
	}
	if sess.ArchivedAt != nil || sess.Preparation != nil {
		if w.ConsumeWake != "" {
			_, err := s.commit(ctx, Write{ConsumeWake: w.ConsumeWake})
			return err
		}
		return errf("conflict", "session cannot accept a scheduled turn")
	}
	if err := l.load(ctx, s.store, id); err != nil {
		return err
	}
	after, err := s.planSend(ctx, l, sess, &w, TurnInput{MessageID: messageID, Text: text, Scheduled: true}, "queue")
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
		if !c.Caller.Has(ScopeSteer) {
			return nil, wire.Errorf(403, `agents.setWake needs the "steer" scope`)
		}
		at, err := paramTime(c.Method, p.At)
		if err != nil {
			return nil, err
		}
		cancel := wire.Val(p.Cancel, false)
		wakeID, message := wire.Val(p.ID, ""), wire.Val(p.Message, "")
		if (at == nil) != cancel || (cancel && message != "") || (!cancel && wakeID != "") {
			return nil, wire.Errorf(wire.CodeBadParams, "pass a wake time (and optional message), or cancel (and optional id)")
		}
		caller, ok := c.Caller.Stored()
		if !ok {
			return nil, wire.Errorf(403, "a wake needs the Outpost MCP key")
		}
		if cancel {
			n, err := s.cancelWakes(c.Ctx, p.SessionID, wakeID, c.Caller)
			if err != nil {
				return nil, WireError(err)
			}
			return wire.AgentsSetWakeResult{Cancelled: wire.Ptr(int64(n))}, nil
		}
		w, err := s.addWake(c.Ctx, p.SessionID, *at, message, caller, c.Caller)
		if err != nil {
			return nil, WireError(err)
		}
		return wire.AgentsSetWakeResult{At: wire.TimePtr(&w.At), ID: wire.Ptr(w.ID)}, nil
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

// timerRows is every cloud timer the store keeps: one row for each pending wake, schedule,
// session reminder and waiting question with a time on it. A paused schedule has a token and
// an empty due_at.
const timerRows = `SELECT session_id, token, due_at FROM agent_pending_wakes
	UNION ALL SELECT session_id, token, due_at FROM named_schedules
 UNION ALL SELECT session_id, token, due_at FROM agent_schedules
	UNION ALL SELECT session_id, token, due_at FROM session_reminders
	UNION ALL SELECT session_id, timer_token, COALESCE(CASE WHEN state='snoozed' THEN snoozed_until ELSE ask_again_at END, '') FROM inbox_questions
	  WHERE timer_token<>'' AND state IN ('open','snoozed')`

// timerTokens is the token of every timer a session holds, for withdrawing them when the session
// is deleted.
func (s *Store) timerTokens(ctx context.Context, sessionID string) ([]string, error) {
	return s.strings(ctx, "SELECT token FROM ("+timerRows+") WHERE session_id=?", sessionID)
}

// wakeTokens is the tokens of a session's pending wakes alone. Completing a session withdraws
// only these: its reminder, and a schedule if it has one, stay.
func (s *Store) wakeTokens(ctx context.Context, sessionID string) ([]string, error) {
	return s.strings(ctx, "SELECT token FROM agent_pending_wakes WHERE session_id=?", sessionID)
}

// errNoScheduler refuses a timer on a machine with no way to register one.
var errNoScheduler = errf("unavailable", "this machine has no wake scheduler")

// withdraw removes cloud timers, best effort: one left behind that still fires finds nothing
// here and does nothing.
func (s *Service) withdraw(ctx context.Context, tokens ...string) {
	if s.ChangeWake == nil {
		return
	}
	for _, token := range tokens {
		_ = s.ChangeWake(ctx, token, nil)
	}
}

// notDue refuses a timer delivered ahead of its time, as "<what> is not due".
func notDue(what string, at, now time.Time) error {
	if now.Before(at) {
		return errors.New(what + " is not due")
	}
	return nil
}

// dueAt reads a delivered timer's stored time, refusing one that is still ahead.
func dueAt(stamp, what string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}, err
	}
	return at, notDue(what, at, time.Now())
}

// PendingTimers is every timer this device holds, by opaque token: pending wakes, running
// schedules and session reminders. A paused schedule has none.
func (s *Service) PendingTimers(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.store.db.QueryContext(ctx, "SELECT token, due_at FROM ("+timerRows+") WHERE due_at <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var token, stamp string
		if err := rows.Scan(&token, &stamp); err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			continue
		}
		out[token] = at
	}
	return out, rows.Err()
}
