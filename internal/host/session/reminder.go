package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// RemindCapability names both the command and the feature advertised to clients.
const RemindCapability = "session.remind"

// Reminder is the owner's reminder about a session. When it is due Outpost notifies their
// devices; the agent is not woken. FiredAt is set once it has gone off, until it is cleared
// (opening the session clears it).
type Reminder struct {
	At      time.Time  `json:"at"`
	FiredAt *time.Time `json:"firedAt,omitempty"`
}

// reminderChange replaces a session's reminder timer in the same transaction as the session:
// token empty removes it.
type reminderChange struct {
	session, token string
	at             time.Time
}

func (c *reminderChange) apply(ctx context.Context, tx *sql.Tx) error {
	if c.token == "" {
		_, err := tx.ExecContext(ctx, "DELETE FROM session_reminders WHERE session_id=?", c.session)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO session_reminders(session_id,token,due_at) VALUES(?,?,?)
	  ON CONFLICT(session_id) DO UPDATE SET token=excluded.token, due_at=excluded.due_at`, c.session, c.token, ts(c.at))
	return err
}

func (s *Store) reminderToken(ctx context.Context, id string) (string, error) {
	var token string
	err := s.db.QueryRowContext(ctx, "SELECT token FROM session_reminders WHERE session_id=?", id).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}

// remind sets, moves or clears a session's reminder (session.remind { at? }; no at clears it,
// and so dismisses one that has gone off). The cloud timer is registered before the session is
// locked, as with wakes, and withdrawn if the write does not happen.
func (s *Service) remind(ctx context.Context, cmd Command) (seq int64, err error) {
	var a struct {
		At *time.Time `json:"at"`
	}
	if len(cmd.Args) > 0 && json.Unmarshal(cmd.Args, &a) != nil {
		return 0, errf("invalid", "bad arguments")
	}
	if a.At != nil && !a.At.After(time.Now()) {
		return 0, errf("invalid", "choose a reminder time in the future")
	}
	if a.At != nil && s.ChangeWake == nil {
		return 0, errf("unavailable", "this machine has no wake scheduler")
	}
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	var token, withdraw string
	defer func() {
		if err != nil && token != "" {
			withdraw = token
		}
		if withdraw != "" && s.ChangeWake != nil {
			_ = s.ChangeWake(ctx, withdraw, nil)
		}
	}()
	if a.At != nil {
		at := a.At.UTC()
		token = wire.NewUUID()
		if err := s.ChangeWake(ctx, token, &at); err != nil {
			return 0, err
		}
	}
	l := s.session(cmd.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, cmd.SessionID)
	if err != nil {
		return 0, err
	}
	if sess == nil {
		return 0, errf("not_found", "no such session")
	}
	if err := l.load(ctx, s.store, sess.ID); err != nil {
		return 0, err
	}
	previous, err := s.store.reminderToken(ctx, sess.ID)
	if err != nil {
		return 0, err
	}
	change := &reminderChange{session: sess.ID, token: token}
	if a.At != nil {
		change.at = a.At.UTC()
		sess.Reminder = &Reminder{At: change.at}
	} else {
		sess.Reminder = nil
	}
	// Not touched: a reminder is not something the agent did.
	seq, err = s.commit(ctx, Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: sess.ID, Op: cmd.Op}, reminder: change, Changes: []any{sess}})
	if err != nil {
		l.loaded = false
		return 0, err
	}
	withdraw = previous
	return seq, nil
}

// deliverReminder goes off for a due reminder timer: the session is marked and the owner's
// devices are told. It reports false when the token is not a reminder's.
func (s *Service) deliverReminder(ctx context.Context, token string) (bool, error) {
	var id, stamp string
	err := s.store.db.QueryRowContext(ctx, "SELECT session_id,due_at FROM session_reminders WHERE token=?", token).Scan(&id, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return true, err
	}
	if time.Now().Before(at) {
		return true, errors.New("reminder is not due")
	}
	l := s.session(id)
	l.mu.Lock()
	sess, err := s.store.Session(ctx, id)
	if err == nil && sess != nil {
		err = l.load(ctx, s.store, id)
	}
	if err != nil {
		l.mu.Unlock()
		return true, err
	}
	w := Write{reminder: &reminderChange{session: id}}
	if sess != nil {
		sess.Reminder = &Reminder{At: at, FiredAt: ptr(time.Now().UTC())}
		w.Changes = []any{sess}
	}
	if _, err = s.commit(ctx, w); err != nil {
		l.loaded = false
	}
	l.mu.Unlock()
	if err != nil || sess == nil {
		return true, err
	}
	if s.Notify != nil {
		message := reminderMessage(sessionName(sess))
		if err := s.Notify(ctx, wire.HostNotifyOperatorParams{SessionID: &sess.ID, Message: &message, Kind: wire.Ptr(wire.NoticeKindSteer)}); err != nil {
			s.Logf("session %s: reminder notification: %v", sess.ID, err)
		}
	}
	return true, nil
}

// reminderMessage is the lock-screen line: one line of at most 200 characters.
func reminderMessage(title string) string {
	title = strings.Join(strings.FieldsFunc(title, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if title == "" {
		return "Reminder"
	}
	if r := []rune(title); len(r) > 180 {
		title = string(r[:179]) + "…"
	}
	return "Reminder: " + title
}

// sessionName is what a person calls the session: its title, else its folder.
func sessionName(sess *Session) string {
	if sess.Title != nil && strings.TrimSpace(*sess.Title) != "" {
		return *sess.Title
	}
	if sess.Preparation != nil && sess.Preparation.Branch != "" {
		return sess.Preparation.Branch
	}
	parts := strings.Split(strings.TrimRight(sess.Cwd, "/"), "/")
	return parts[len(parts)-1]
}
