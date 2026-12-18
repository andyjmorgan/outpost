package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/storeversion"
	_ "modernc.org/sqlite"
)

// Store is the SQLite database. The entity tables are the truth; the event log is a tail kept
// for resume and command retries.
type Store struct{ db *sql.DB }

const schemaSQL = `
CREATE TABLE IF NOT EXISTS worktree_drafts (session_id TEXT PRIMARY KEY, payload TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, harness TEXT NOT NULL, status TEXT NOT NULL, payload TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_pending_wakes (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, token TEXT UNIQUE NOT NULL, due_at TEXT NOT NULL, caller TEXT NOT NULL, message TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS agent_pending_wakes_session ON agent_pending_wakes (session_id, due_at);
CREATE TABLE IF NOT EXISTS session_reminders (session_id TEXT PRIMARY KEY, token TEXT UNIQUE NOT NULL, due_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_schedules (session_id TEXT PRIMARY KEY, token TEXT UNIQUE NOT NULL, caller TEXT NOT NULL, definition TEXT NOT NULL, due_at TEXT NOT NULL, revision TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_timer_imports (session_id TEXT PRIMARY KEY, payload TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_documents (session_id TEXT PRIMARY KEY, document TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS turns (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, ordinal INTEGER NOT NULL, status TEXT NOT NULL, payload TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS turns_session ON turns (session_id, ordinal);
CREATE TABLE IF NOT EXISTS items (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, turn_id TEXT NOT NULL, ordinal INTEGER NOT NULL, native_id TEXT, status TEXT NOT NULL, payload TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS items_session ON items (session_id, ordinal);
CREATE INDEX IF NOT EXISTS items_native ON items (session_id, native_id);
CREATE INDEX IF NOT EXISTS items_turn ON items (turn_id, ordinal);
CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, native_id TEXT NOT NULL, status TEXT NOT NULL, payload TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS requests_session ON requests (session_id, status);
CREATE TABLE IF NOT EXISTS events (seq INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, session_id TEXT NOT NULL, type TEXT NOT NULL, command_id TEXT, payload TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS events_session ON events (session_id, seq);
CREATE TABLE IF NOT EXISTS receipts (command_id TEXT PRIMARY KEY, session_id TEXT NOT NULL, op TEXT NOT NULL, result_seq INTEGER NOT NULL, accepted_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS outbox (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, kind TEXT NOT NULL, process_bound INTEGER NOT NULL, status TEXT NOT NULL, payload TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS outbox_status ON outbox (status);
CREATE INDEX IF NOT EXISTS items_open ON items (session_id, ordinal) WHERE status IN ('running','waiting');
CREATE INDEX IF NOT EXISTS outbox_session_kind ON outbox (session_id, kind, created_at);
CREATE INDEX IF NOT EXISTS receipts_accepted ON receipts (accepted_at);
CREATE TABLE IF NOT EXISTS host_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS task_output (session_id TEXT NOT NULL, task_id TEXT NOT NULL, text TEXT NOT NULL, truncated INTEGER NOT NULL, updated INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (session_id, task_id));
CREATE TABLE IF NOT EXISTS inbox_notes (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, request_id TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, read_at TEXT);
CREATE INDEX IF NOT EXISTS inbox_notes_created ON inbox_notes (created_at DESC);
CREATE INDEX IF NOT EXISTS inbox_notes_session ON inbox_notes (session_id, created_at DESC);
`

// Open opens (and creates) the database at path.
func Open(path string) (*Store, error) {
	version, err := storeversion.Read(path)
	if err != nil {
		return nil, err
	}
	if err := storeversion.Check(version, storeversion.Supported); err != nil {
		return nil, err
	}
	// The store holds prompts, replies and what commands printed. It is the person's alone,
	// whatever the directory it sits in allows: made 0600 before SQLite opens it (which would
	// make it 0644), and its journal files take the same mode.
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Chmod(path+suffix, 0o600)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	// One connection: every write is one transaction at a time, and reads see what was committed.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL + namedScheduleSchema + questionSchema); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateWakes(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Receipt records that a command was accepted, and the sequence its changes ended at.
type Receipt struct {
	CommandID string
	SessionID string
	Op        string
	ResultSeq int64
}

// Effect is a side effect to carry out after the commit. A process-bound effect is tied to the
// harness process that was running when it was recorded: if that process is gone, it is
// cancelled, never sent again.
type Effect struct {
	ID           string
	SessionID    string
	Kind         string
	ProcessBound bool
	Payload      json.RawMessage
	Status       string // pending | sending | done | failed | cancelled | uncertain
}

// Effect statuses. Sending is recorded just before an instruction is handed to a harness: after
// a restart it means the harness may have it, so it is never sent again.
const (
	EffectPending   = "pending"
	EffectSending   = "sending"
	EffectCancelled = "cancelled"
	EffectDone      = "done"
	EffectFailed    = "failed"
	// EffectUncertain: handed to a harness that never answered. Kept as long as receipts, so
	// the command it was for is never sent again while a client may still retry it.
	EffectUncertain = "uncertain"
)

// Finished sets an outbox row's status as part of a write.
type Finished struct {
	ID     string
	Status string
}

// Write is one transaction. Changes holds *Session, *Turn, *Item, *Request (upserts, in the
// order their events should appear), Removed (a session deleted) and TurnRemoved (a queued turn
// taken back or moved). Copies holds turns, items and requests written without an event each:
// history copied into a session nobody is following yet, which a client reads as a snapshot.
type Write struct {
	agentTransfer  *agentTransfer
	schedule       *scheduleChange
	namedSchedule  *namedScheduleWrite
	namedSchedules []*namedScheduleWrite
	importedRuns   []ScheduleRun
	// importedQuestions are a restored agent's questions, written for importedQuestionsFor.
	importedQuestions    []archivedQuestion
	importedQuestionsFor string
	reminder             *reminderChange
	// questions are questions closed, and steps added to their histories, with this write.
	questions     []questionWrite
	ConsumeWake   string
	ClearWakes    string
	Draft         *worktreeDraft
	ClearDraft    string
	Receipt       *Receipt
	AgentDocument *AgentDocument
	// Creates names sessions this write makes. Each must not exist yet, checked in the same
	// transaction, so two commands that make the same id never mix two conversations under it:
	// the second gets ErrSessionExists.
	Creates []string
	Changes []any
	Copies  []any
	Effects []Effect
	// Finish settles outbox rows in the same transaction as the rest.
	Finish []Finished
}

// Removed deletes a session and everything in it.
type Removed struct{ SessionID string }

// TurnRemoved deletes a turn and its items: a queued message taken back, or moved into the
// running turn (its item is written again after this, under that turn).
type TurnRemoved struct{ SessionID, TurnID string }

// ErrDuplicateCommand: the command id already has a receipt.
var ErrDuplicateCommand = errors.New("command already recorded")

// ErrSessionExists: a write meant to make a session that is already there.
var ErrSessionExists = errors.New("that session already exists")

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// Commit applies a write atomically and returns the events it produced, in order.
func (s *Store) Commit(ctx context.Context, w Write) ([]Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	var commandID *string
	if w.Receipt != nil {
		commandID = &w.Receipt.CommandID
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO receipts (command_id, session_id, op, result_seq, accepted_at) VALUES (?,?,?,0,?)`,
			w.Receipt.CommandID, w.Receipt.SessionID, w.Receipt.Op, ts(now))
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrDuplicateCommand
		}
	}
	for _, id := range w.Creates {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ?`, id).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, ErrSessionExists
		}
	}
	if w.Draft != nil {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO worktree_drafts(session_id,payload) VALUES(?,?)", w.Draft.SessionID, string(body(w.Draft))); err != nil {
			return nil, err
		}
	}
	if w.ClearDraft != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM worktree_drafts WHERE session_id=?", w.ClearDraft); err != nil {
			return nil, err
		}
	}
	if w.agentTransfer != nil {
		if err := w.agentTransfer.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	if err := restoreQuestions(ctx, tx, w.importedQuestionsFor, w.importedQuestions); err != nil {
		return nil, err
	}
	for _, change := range w.questions {
		if err := change.apply(ctx, tx, now); err != nil {
			return nil, err
		}
	}
	for i := range w.importedRuns {
		change := namedScheduleWrite{run: &w.importedRuns[i]}
		if err := change.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	for _, change := range w.namedSchedules {
		if err := change.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	if w.namedSchedule != nil {
		if err := w.namedSchedule.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	if w.schedule != nil {
		if err := w.schedule.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	if w.reminder != nil {
		if err := w.reminder.apply(ctx, tx); err != nil {
			return nil, err
		}
	}
	if w.ConsumeWake != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_pending_wakes WHERE token=?", w.ConsumeWake); err != nil {
			return nil, err
		}
	}
	if w.ClearWakes != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_pending_wakes WHERE session_id=?", w.ClearWakes); err != nil {
			return nil, err
		}
	}
	if doc := w.AgentDocument; doc != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_documents (session_id, document) VALUES (?,?) ON CONFLICT(session_id) DO UPDATE SET document=excluded.document`, doc.ID, doc.Document); err != nil {
			return nil, err
		}
	}
	for _, c := range w.Copies {
		if _, _, _, err := upsert(ctx, tx, c, true); err != nil {
			return nil, err
		}
	}
	// A write often names the same session more than once (each step of an event touches it).
	// Every copy is the same pointer marshalled in this one transaction, so they are identical:
	// only the last is written and announced.
	last := map[*Session]int{}
	for i, c := range w.Changes {
		if sess, ok := c.(*Session); ok {
			last[sess] = i
		}
	}
	for sess := range last {
		if slices.Contains(w.Creates, sess.ID) {
			w.noteRepositoryTags(sess, repositoryTags{})
		}
	}
	events := make([]Event, 0, len(w.Changes))
	for i, c := range w.Changes {
		if sess, ok := c.(*Session); ok && last[sess] != i {
			continue
		}
		typ, sessionID, payload, err := upsert(ctx, tx, c, false)
		if err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO events (at, session_id, type, command_id, payload) VALUES (?,?,?,?,?)`,
			ts(now), sessionID, typ, commandID, payload)
		if err != nil {
			return nil, err
		}
		seq, _ := res.LastInsertId()
		events = append(events, Event{Seq: seq, At: now, CommandID: commandID, Type: typ, SessionID: sessionID, Entity: payload})
	}
	for sess := range last {
		if err := keepRunSession(ctx, tx, sess); err != nil {
			return nil, err
		}
	}
	for _, e := range w.Effects {
		if _, err := tx.ExecContext(ctx, `INSERT INTO outbox (id, session_id, kind, process_bound, status, payload, created_at) VALUES (?,?,?,?,?,?,?)`,
			e.ID, e.SessionID, e.Kind, e.ProcessBound, EffectPending, string(e.Payload), ts(now)); err != nil {
			return nil, err
		}
	}
	for _, f := range w.Finish {
		if _, err := tx.ExecContext(ctx, `UPDATE outbox SET status = ? WHERE id = ?`, f.Status, f.ID); err != nil {
			return nil, err
		}
	}
	if w.Receipt != nil {
		seq, err := headTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE receipts SET result_seq = ? WHERE command_id = ?`, seq, w.Receipt.CommandID); err != nil {
			return nil, err
		}
	}
	return events, tx.Commit()
}

// upsert writes one entity (or removes a session) and says what event describes it.
func upsert(ctx context.Context, tx *sql.Tx, c any, insertOnly bool) (typ, sessionID string, payload []byte, err error) {
	// A copied history may come from another machine. An ID collision must
	// roll back the entire import, never replace a row of a different chat.
	onConflict := func(update string) string {
		if insertOnly {
			return ""
		}
		return " ON CONFLICT(id) DO UPDATE SET " + update
	}
	switch v := c.(type) {
	case *Session:
		typ, sessionID = EventSessionUpdated, v.ID
		payload, _ = json.Marshal(v)
		if _, err = tx.ExecContext(ctx, `INSERT INTO sessions (id, harness, status, payload) VALUES (?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET status=excluded.status, payload=excluded.payload`, v.ID, v.Harness, v.Status, payload); err != nil {
			return
		}
		// Output is kept only for the tasks the session still lists, running or recent.
		kept, _ := json.Marshal(v.keptTasks())
		_, err = tx.ExecContext(ctx, `DELETE FROM task_output WHERE session_id = ? AND task_id NOT IN (SELECT value FROM json_each(?))`, v.ID, string(kept))
	case repositoryTags:
		typ, sessionID, payload = EventSessionTagsChanged, v.sessionID, body(v)
	case *Turn:
		typ, sessionID = EventTurnUpdated, v.SessionID
		payload, _ = json.Marshal(v)
		_, err = tx.ExecContext(ctx, `INSERT INTO turns (id, session_id, ordinal, status, payload) VALUES (?,?,?,?,?)`+onConflict("ordinal=excluded.ordinal, status=excluded.status, payload=excluded.payload"), v.ID, v.SessionID, v.Ordinal, v.Status, payload)
		if err == nil {
			err = keepRunTurn(ctx, tx, v)
		}
	case *Item:
		typ, sessionID = EventItemUpdated, v.SessionID
		payload, _ = json.Marshal(v)
		// The turn and place are written again too: a message a harness would not take into a
		// running turn moves to a turn of its own.
		_, err = tx.ExecContext(ctx, `INSERT INTO items (id, session_id, turn_id, ordinal, native_id, status, payload) VALUES (?,?,?,?,?,?,?)`+onConflict("turn_id=excluded.turn_id, ordinal=excluded.ordinal, status=excluded.status, payload=excluded.payload"),
			v.ID, v.SessionID, v.TurnID, v.Ordinal, v.NativeID, v.Status, payload)
	case *Request:
		typ, sessionID = EventRequestUpdated, v.SessionID
		payload, _ = json.Marshal(v)
		_, err = tx.ExecContext(ctx, `INSERT INTO requests (id, session_id, native_id, status, payload) VALUES (?,?,?,?,?)`+onConflict("status=excluded.status, payload=excluded.payload"), v.ID, v.SessionID, v.NativeID, v.Status, payload)
	case Removed:
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO schedule_timer_outbox SELECT token,'' FROM named_schedules WHERE session_id=?", v.SessionID); err != nil {
			return
		}
		typ, sessionID = EventSessionRemoved, v.SessionID
		payload, _ = json.Marshal(map[string]string{"id": v.SessionID})
		// A named agent's questions and their history go with its chat.
		if _, err = tx.ExecContext(ctx, `DELETE FROM inbox_question_events WHERE question_id IN (SELECT id FROM inbox_questions WHERE session_id = ?)`, v.SessionID); err != nil {
			return
		}
		for _, table := range []string{"turns", "items", "requests", "outbox", "worktree_drafts", "task_output", "inbox_notes", "inbox_questions"} {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE session_id = ?`, v.SessionID); err != nil {
				return
			}
		}
		// A named agent's profile document, pending wakes and schedule go with its permanent chat.
		for _, table := range []string{"named_schedule_agents", "named_schedules", "schedule_runs", "schedule_commands", "schedule_audit", "agent_timer_imports", "agent_documents", "agent_pending_wakes", "agent_schedules", "session_reminders"} {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE session_id = ?`, v.SessionID); err != nil {
				return
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, v.SessionID)
	case TurnRemoved:
		if err = removeRunTurn(ctx, tx, v.TurnID); err != nil {
			return
		}
		typ, sessionID = EventTurnRemoved, v.SessionID
		payload, _ = json.Marshal(map[string]string{"id": v.TurnID, "sessionId": v.SessionID})
		if _, err = tx.ExecContext(ctx, `DELETE FROM items WHERE session_id = ? AND turn_id = ?`, v.SessionID, v.TurnID); err != nil {
			return
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM turns WHERE session_id = ? AND id = ?`, v.SessionID, v.TurnID)
	default:
		err = fmt.Errorf("session store: cannot write %T", c)
	}
	return
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func headTx(ctx context.Context, q querier) (int64, error) {
	var seq sql.NullInt64
	// sqlite_sequence holds the highest sequence ever issued, even after old events are pruned.
	err := q.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'events'`).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq.Int64, err
}

// Head is the sequence of the latest event ever committed.
func (s *Store) Head(ctx context.Context) (int64, error) { return headTx(ctx, s.db) }

// Tail is the oldest sequence still in the log (0 when the log is empty).
func (s *Store) Tail(ctx context.Context) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(seq) FROM events`).Scan(&seq)
	return seq.Int64, err
}

// GetReceipt returns the receipt for a command id, or nil.
func (s *Store) GetReceipt(ctx context.Context, commandID string) (*Receipt, error) {
	r := Receipt{CommandID: commandID}
	err := s.db.QueryRowContext(ctx, `SELECT session_id, op, result_seq FROM receipts WHERE command_id = ?`, commandID).Scan(&r.SessionID, &r.Op, &r.ResultSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func queryPayloads[T any](ctx context.Context, db *sql.DB, query string, args ...any) ([]*T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*T
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		v := new(T)
		if err := json.Unmarshal([]byte(payload), v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func one[T any](list []*T, err error) (*T, error) {
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (s *Store) Session(ctx context.Context, id string) (*Session, error) {
	return one(queryPayloads[Session](ctx, s.db, `SELECT payload FROM sessions WHERE id = ?`, id))
}

func (s *Store) Sessions(ctx context.Context) ([]*Session, error) {
	return queryPayloads[Session](ctx, s.db, `SELECT payload FROM sessions ORDER BY id`)
}

func (s *Store) Turn(ctx context.Context, id string) (*Turn, error) {
	return one(queryPayloads[Turn](ctx, s.db, `SELECT payload FROM turns WHERE id = ?`, id))
}

func (s *Store) Turns(ctx context.Context, sessionID string) ([]*Turn, error) {
	return queryPayloads[Turn](ctx, s.db, `SELECT payload FROM turns WHERE session_id = ? ORDER BY ordinal`, sessionID)
}

func (s *Store) TurnsWithStatus(ctx context.Context, sessionID, status string) ([]*Turn, error) {
	return queryPayloads[Turn](ctx, s.db, `SELECT payload FROM turns WHERE session_id = ? AND status = ? ORDER BY ordinal`, sessionID, status)
}

// Items returns up to limit items with ordinal below before (0: the newest), oldest first.
func (s *Store) Items(ctx context.Context, sessionID string, before, limit int) ([]*Item, error) {
	if before <= 0 {
		before = 1 << 60
	}
	items, err := queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE session_id = ? AND ordinal < ? ORDER BY ordinal DESC LIMIT ?`, sessionID, before, limit)
	slices.Reverse(items)
	return items, err
}

func (s *Store) Item(ctx context.Context, id string) (*Item, error) {
	return one(queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE id = ?`, id))
}

func (s *Store) ItemByNative(ctx context.Context, sessionID, nativeID string) (*Item, error) {
	return one(queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE session_id = ? AND native_id = ?`, sessionID, nativeID))
}

// TurnMessage returns the first user message of a turn, however much the session has said
// since: what a queued turn is to send.
func (s *Store) TurnMessage(ctx context.Context, turnID string) (*Item, error) {
	return one(queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE turn_id = ? AND json_extract(payload, '$.type') = 'user_message' ORDER BY ordinal LIMIT 1`, turnID))
}

// TurnMessages are every user message of a turn, in order: a turn that delivers answers
// holds one per question.
func (s *Store) TurnMessages(ctx context.Context, turnID string) ([]*Item, error) {
	return queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE turn_id = ? AND json_extract(payload, '$.type') = 'user_message' ORDER BY ordinal`, turnID)
}

func (s *Store) OpenItems(ctx context.Context, sessionID string) ([]*Item, error) {
	return queryPayloads[Item](ctx, s.db, `SELECT payload FROM items WHERE session_id = ? AND status IN ('running','waiting') ORDER BY ordinal`, sessionID)
}

func (s *Store) Request(ctx context.Context, id string) (*Request, error) {
	r, err := one(queryPayloads[Request](ctx, s.db, `SELECT payload FROM requests WHERE id = ?`, id))
	if r != nil {
		err = s.db.QueryRowContext(ctx, `SELECT native_id FROM requests WHERE id = ?`, id).Scan(&r.NativeID)
	}
	return r, err
}

func (s *Store) RequestByNative(ctx context.Context, sessionID, nativeID string) (*Request, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM requests WHERE session_id = ? AND native_id = ? ORDER BY id DESC LIMIT 1`, sessionID, nativeID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.Request(ctx, id)
}

func (s *Store) Requests(ctx context.Context, sessionID string, onlyPending bool) ([]*Request, error) {
	q := `SELECT id FROM requests WHERE session_id = ?`
	if onlyPending {
		q += ` AND status = 'pending'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := make([]*Request, 0, len(ids))
	for _, id := range ids {
		r, err := s.Request(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// hasNativeHistory distinguishes an empty harness opened by inspection from one that has
// worked on a prompt. A first launch that failed before acquiring a native ID is retryable.
func (s *Store) hasNativeHistory(ctx context.Context, sess *Session) (bool, error) {
	var history bool
	var through int
	if sess.Agent != nil {
		through = sess.Agent.HistoryThrough
	}
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM turns WHERE session_id = ? AND ordinal > ? AND (status = 'completed' OR (? AND status IN ('failed', 'interrupted')))
	) OR EXISTS (SELECT 1 FROM items WHERE session_id = ? AND native_id IS NOT NULL)`,
		sess.ID, through, sess.NativeID != nil, sess.ID).Scan(&history)
	return history, err
}

// MaxOrdinals returns the highest turn and item ordinals in a session.
func (s *Store) MaxOrdinals(ctx context.Context, sessionID string) (turn, item int, err error) {
	var t, i sql.NullInt64
	if err = s.db.QueryRowContext(ctx, `SELECT MAX(ordinal) FROM turns WHERE session_id = ?`, sessionID).Scan(&t); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT MAX(ordinal) FROM items WHERE session_id = ?`, sessionID).Scan(&i)
	return int(t.Int64), int(i.Int64), err
}

// EventsAfter returns events with seq above after, for one session ("" for all), oldest first.
func (s *Store) EventsAfter(ctx context.Context, sessionID string, after int64, limit int) ([]Event, error) {
	q, args := `SELECT seq, at, session_id, type, command_id, payload FROM events WHERE seq > ?`, []any{after}
	if sessionID != "" {
		q += ` AND session_id = ?`
		args = append(args, sessionID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY seq LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at, payload string
		var cmd sql.NullString
		if err := rows.Scan(&e.Seq, &at, &e.SessionID, &e.Type, &cmd, &payload); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		if cmd.Valid {
			e.CommandID = &cmd.String
		}
		e.Entity = json.RawMessage(payload)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SessionEventThrough reports whether the log still holds an event of this session at or below
// seq: whether a client whose cursor is seq can have seen the session at all.
func (s *Store) SessionEventThrough(ctx context.Context, sessionID string, seq int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM events WHERE session_id = ? AND seq <= ? LIMIT 1)`, sessionID, seq).Scan(&n)
	return n > 0, err
}

// Retention is how long the store keeps what is only needed for a while.
type Retention struct {
	// Events older than this are dropped, and beyond PerSession a session's older events are
	// dropped whatever their age.
	Events     time.Duration
	PerSession int
	// Receipts: how long a command can be retried and get its first result.
	Receipts time.Duration
	// Outbox rows that are finished (done, failed, cancelled) are kept this long; a restart
	// looks back at them to see whether a turn was stopped.
	Outbox time.Duration
	// Notes: durable agent notifications older than this are pruned automatically.
	Notes time.Duration
	// ReadNotes: read durable notifications are pruned this long after being read.
	ReadNotes time.Duration
}

// PruneInboxNotes deletes expired durable notes (read notes past readTTL, any note past unreadTTL)
// and returns the removed IDs so live subscribers can drop them.
func (s *Store) PruneInboxNotes(ctx context.Context, unreadTTL, readTTL time.Duration, now time.Time) ([]string, error) {
	if unreadTTL <= 0 && readTTL <= 0 {
		return nil, nil
	}
	var conds []string
	var args []any
	if unreadTTL > 0 {
		conds = append(conds, `created_at < ?`)
		args = append(args, ts(now.Add(-unreadTTL)))
	}
	if readTTL > 0 {
		conds = append(conds, `(read_at IS NOT NULL AND read_at < ?)`)
		args = append(args, ts(now.Add(-readTTL)))
	}
	where := strings.Join(conds, " OR ")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM inbox_notes WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM inbox_notes WHERE `+where, args...); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// Prune drops what retention no longer covers. The newest event is always kept; Head would be
// known without it, but a log that is never empty keeps Tail meaningful.
func (s *Store) Prune(ctx context.Context, r Retention, now time.Time) error {
	steps := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM events WHERE at < ? AND seq < (SELECT MAX(seq) FROM events)`, []any{ts(now.Add(-r.Events))}},
		{`DELETE FROM events WHERE seq IN (SELECT seq FROM (SELECT seq, ROW_NUMBER() OVER (PARTITION BY session_id ORDER BY seq DESC) AS n FROM events) WHERE n > ?)
			AND seq < (SELECT MAX(seq) FROM events)`, []any{r.PerSession}},
		{`DELETE FROM receipts WHERE accepted_at < ?`, []any{ts(now.Add(-r.Receipts))}},
		{`DELETE FROM outbox WHERE status IN ('done','failed','cancelled') AND created_at < ?`, []any{ts(now.Add(-r.Outbox))}},
		{`DELETE FROM outbox WHERE status = 'uncertain' AND created_at < ?`, []any{ts(now.Add(-r.Receipts))}},
	}
	for _, st := range steps {
		if _, err := s.db.ExecContext(ctx, st.query, st.args...); err != nil {
			return err
		}
	}
	if _, err := s.PruneInboxNotes(ctx, r.Notes, r.ReadNotes, now); err != nil {
		return err
	}
	return nil
}

// PendingEffects returns the outbox rows not yet carried out, or being handed over.
func (s *Store) PendingEffects(ctx context.Context) ([]Effect, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, session_id, kind, process_bound, payload, status FROM outbox WHERE status IN ('pending','sending') ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Effect
	for rows.Next() {
		var e Effect
		var payload string
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Kind, &e.ProcessBound, &payload, &e.Status); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(payload)
		out = append(out, e)
	}
	return out, rows.Err()
}

// EffectStatus is an outbox row's status, or "" when there is none.
func (s *Store) EffectStatus(ctx context.Context, id string) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM outbox WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return status, err
}

// FinishEffect marks an outbox row done, failed or cancelled.
func (s *Store) FinishEffect(ctx context.Context, id, status string) error {
	// An in-flight call can return after completion cancelled it. Its result cannot undo
	// that cancellation, including when it was just about to mark itself as sending.
	_, err := s.db.ExecContext(ctx, `UPDATE outbox SET status = ? WHERE id = ? AND status != 'cancelled'`, status, id)
	return err
}

// EffectSince reports whether an effect of a kind was recorded for a session at or after a time,
// whatever became of it.
func (s *Store) EffectSince(ctx context.Context, sessionID, kind string, since time.Time) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE session_id = ? AND kind = ? AND created_at >= ?`,
		sessionID, kind, ts(since)).Scan(&n)
	return n > 0, err
}
