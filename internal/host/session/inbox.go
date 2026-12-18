package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// InboxCapability is advertised by hosts that persist durable agent notes and track unread
// worker sessions (inbox.watch, inbox.markSession, inbox.updateNote).
const InboxCapability = "inbox.watch"

// Retention and size bounds for durable agent notes.
const (
	InboxReadTTL           = 7 * 24 * time.Hour
	InboxNoteTTL           = 30 * 24 * time.Hour
	InboxMaxNotesPerHost   = 200
	InboxMaxNotesPerSess   = 20
	InboxMaxNoteTitleRunes = 200
	InboxMaxNoteBodyBytes  = 32 << 10 // 32 KiB
	inboxPreviewMaxRunes   = 220
)

// InboxNote is a durable notification or review message posted by an agent via notify_operator.
type InboxNote struct {
	ID        string     `json:"id"`
	SessionID string     `json:"sessionId,omitempty"`
	Kind      string     `json:"kind"` // steer | info
	Title     string     `json:"title,omitempty"`
	Body      string     `json:"body"`
	RequestID string     `json:"requestId,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadAt    *time.Time `json:"readAt,omitempty"`
}

func (n InboxNote) wire() wire.InboxNote {
	return wire.InboxNote{
		ID:        n.ID,
		SessionID: wire.Opt(n.SessionID),
		Kind:      wire.NoticeKind(n.Kind),
		Title:     wire.Opt(n.Title),
		Body:      n.Body,
		RequestID: wire.Opt(n.RequestID),
		// The note a question's alert leaves is kept under the question's own id.
		QuestionID: wire.Opt(questionOfNote(n.ID)),
		Reason:     wire.Opt(wire.NoticeReason(n.Reason)),
		CreatedAt:  wire.Time(n.CreatedAt),
		ReadAt:     wire.TimePtr(n.ReadAt),
	}
}

// InboxEvent is pushed over inbox.events to connected inbox.watch subscribers.
type InboxEvent struct {
	Type     wire.InboxEventType
	ID       string
	Note     *InboxNote
	Question *InboxQuestion
}

func (e InboxEvent) wire() wire.InboxEvent {
	out := wire.InboxEvent{Type: e.Type, ID: e.ID}
	if e.Note != nil {
		w := e.Note.wire()
		out.Note = &w
	}
	if e.Question != nil {
		w := e.Question.wireCard()
		out.Question = &w
	}
	return out
}

type inboxSubscriber struct {
	C      chan InboxEvent
	mu     sync.Mutex
	closed bool
	lost   bool
}

func (s *inboxSubscriber) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.C)
	}
	s.mu.Unlock()
}

func (s *inboxSubscriber) Lost() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lost
}

type inboxHub struct {
	mu   sync.Mutex
	subs map[*inboxSubscriber]struct{}
}

func newInboxHub() *inboxHub { return &inboxHub{subs: map[*inboxSubscriber]struct{}{}} }

func (h *inboxHub) subscribe() *inboxSubscriber {
	sub := &inboxSubscriber{C: make(chan InboxEvent, 256)}
	h.mu.Lock()
	h.subs[sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

func (h *inboxHub) unsubscribe(sub *inboxSubscriber) {
	h.mu.Lock()
	delete(h.subs, sub)
	h.mu.Unlock()
	sub.Close()
}

func (h *inboxHub) publish(events ...InboxEvent) {
	if len(events) == 0 {
		return
	}
	h.mu.Lock()
	subs := make([]*inboxSubscriber, 0, len(h.subs))
	for sub := range h.subs {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	for _, sub := range subs {
		sub.mu.Lock()
		for _, e := range events {
			if sub.closed {
				break
			}
			select {
			case sub.C <- e:
			default:
				sub.lost = true
				sub.closed = true
				close(sub.C)
			}
		}
		sub.mu.Unlock()
	}
}

// clipRunes trims s and bounds it to at most max runes with an ellipsis when shortened.
func clipRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max-1 {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String()) + "…"
}

// clipUTF8Bytes trims s and bounds its UTF-8 byte length cleanly on a rune boundary.
func clipUTF8Bytes(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// compactPreview turns a markdown assistant reply into a clean single-line preview.
func compactPreview(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var lines []string
	inFence := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" {
			continue
		}
		// Skip standalone markdown image lines so previews stay readable prose.
		if strings.HasPrefix(line, "![") && strings.HasSuffix(line, ")") {
			continue
		}
		line = strings.TrimLeft(line, "#>-* ")
		if line != "" {
			lines = append(lines, line)
			if len(strings.Join(lines, " ")) >= inboxPreviewMaxRunes {
				break
			}
		}
	}
	if len(lines) == 0 {
		return clipRunes(strings.Join(strings.Fields(text), " "), inboxPreviewMaxRunes)
	}
	return clipRunes(strings.Join(strings.Fields(strings.Join(lines, " ")), " "), inboxPreviewMaxRunes)
}

// previewFromChanges inspects items being committed in the current write for the newest
// non-empty assistant reply in turnID.
func previewFromChanges(changes []any, turnID string) string {
	for i := len(changes) - 1; i >= 0; i-- {
		item, ok := changes[i].(*Item)
		if !ok || item.ParentItemID != nil || item.Type != "assistant_message" {
			continue
		}
		if turnID != "" && item.TurnID != turnID {
			continue
		}
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(item.Body, &body) == nil {
			if p := compactPreview(body.Text); p != "" {
				return p
			}
		}
	}
	return ""
}

// latestReplyPreview reads the newest non-empty completed assistant message for turnID (or the
// session overall when turnID is empty) from the store.
func (s *Store) latestReplyPreview(ctx context.Context, sessionID, turnID string) string {
	var rows *sql.Rows
	var err error
	if turnID != "" {
		rows, err = s.db.QueryContext(ctx, `SELECT payload FROM items WHERE session_id=? AND turn_id=? ORDER BY ordinal DESC LIMIT 24`, sessionID, turnID)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT payload FROM items WHERE session_id=? ORDER BY ordinal DESC LIMIT 24`, sessionID)
	}
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var item Item
		if json.Unmarshal([]byte(raw), &item) != nil {
			continue
		}
		if item.ParentItemID != nil || item.Type != "assistant_message" {
			continue
		}
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(item.Body, &body) == nil {
			if p := compactPreview(body.Text); p != "" {
				return p
			}
		}
	}
	return ""
}

// AddInboxNote persists a durable agent note, enforcing per-session and per-host caps, and
// returns the saved note plus the IDs of any evicted oldest notes.
func (s *Store) AddInboxNote(ctx context.Context, n InboxNote) (InboxNote, []string, error) {
	if n.ID == "" {
		n.ID = newID("not")
	}
	if n.Kind == "" {
		n.Kind = string(wire.NoticeKindSteer)
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	} else {
		n.CreatedAt = n.CreatedAt.UTC()
	}
	n.Title = clipRunes(n.Title, InboxMaxNoteTitleRunes)
	n.Body = clipUTF8Bytes(n.Body, InboxMaxNoteBodyBytes)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return InboxNote{}, nil, err
	}
	defer tx.Rollback()
	var readAt *string
	if n.ReadAt != nil {
		s := ts(*n.ReadAt)
		readAt = &s
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO inbox_notes (id, session_id, kind, title, body, request_id, reason, created_at, read_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		n.ID, n.SessionID, n.Kind, n.Title, n.Body, n.RequestID, n.Reason, ts(n.CreatedAt), readAt,
	); err != nil {
		return InboxNote{}, nil, err
	}

	var evicted []string
	collectEvict := func(query string, args ...any) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			evicted = append(evicted, id)
		}
		return rows.Err()
	}
	if n.SessionID != "" {
		if err := collectEvict(
			`SELECT id FROM inbox_notes WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?`,
			n.SessionID, InboxMaxNotesPerSess,
		); err != nil {
			return InboxNote{}, nil, err
		}
	}
	if err := collectEvict(
		`SELECT id FROM inbox_notes ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?`,
		InboxMaxNotesPerHost,
	); err != nil {
		return InboxNote{}, nil, err
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(evicted))
	for _, id := range evicted {
		if id == n.ID || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
		if _, err := tx.ExecContext(ctx, `DELETE FROM inbox_notes WHERE id=?`, id); err != nil {
			return InboxNote{}, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return InboxNote{}, nil, err
	}
	return n, unique, nil
}

// ListInboxNotes returns all stored durable notes, newest first.
func (s *Store) ListInboxNotes(ctx context.Context) ([]InboxNote, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, kind, title, body, request_id, reason, created_at, read_at FROM inbox_notes ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxNote{}
	for rows.Next() {
		n, err := scanInboxNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func scanInboxNote(sc interface{ Scan(dest ...any) error }) (InboxNote, error) {
	var n InboxNote
	var createdStr string
	var readStr sql.NullString
	if err := sc.Scan(&n.ID, &n.SessionID, &n.Kind, &n.Title, &n.Body, &n.RequestID, &n.Reason, &createdStr, &readStr); err != nil {
		return InboxNote{}, err
	}
	if t, err := time.Parse(time.RFC3339Nano, createdStr); err == nil {
		n.CreatedAt = t
	}
	if readStr.Valid && readStr.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, readStr.String); err == nil {
			n.ReadAt = &t
		}
	}
	return n, nil
}

// GetInboxNote loads one note by id, or nil when missing.
func (s *Store) GetInboxNote(ctx context.Context, id string) (*InboxNote, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, session_id, kind, title, body, request_id, reason, created_at, read_at FROM inbox_notes WHERE id=?`, id)
	n, err := scanInboxNote(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// DeleteSessionInboxNotes removes all durable notes belonging to sessionID and returns their IDs.
func (s *Store) DeleteSessionInboxNotes(ctx context.Context, sessionID string) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM inbox_notes WHERE session_id=?`, sessionID)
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM inbox_notes WHERE session_id=?`, sessionID); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// RecordInboxNote saves a durable agent note in SQLite and notifies live inbox.watch subscribers.
func (s *Service) RecordInboxNote(ctx context.Context, n InboxNote) (InboxNote, error) {
	saved, evicted, err := s.store.AddInboxNote(ctx, n)
	if err != nil {
		return InboxNote{}, err
	}
	events := make([]InboxEvent, 0, 1+len(evicted))
	events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteAdded, ID: saved.ID, Note: &saved})
	for _, id := range evicted {
		events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
	}
	s.inbox.publish(events...)
	return saved, nil
}

// WatchInbox returns the current durable notes and questions, and a live subscription for
// changes to either.
func (s *Service) WatchInbox(ctx context.Context) (*inboxSubscriber, []InboxNote, []InboxQuestion, error) {
	sub := s.inbox.subscribe()
	notes, err := s.store.ListInboxNotes(ctx)
	var questions []InboxQuestion
	if err == nil {
		questions, err = s.store.ListQuestions(ctx, false, "")
	}
	if err != nil {
		s.inbox.unsubscribe(sub)
		return nil, nil, nil, err
	}
	return sub, notes, questions, nil
}

// UpdateInboxNote marks one note (or all notes when id is empty) read, unread, or dismissed.
func (s *Service) UpdateInboxNote(ctx context.Context, id string, action wire.InboxNoteAction) error {
	now := time.Now().UTC()
	switch action {
	case wire.InboxNoteActionDismiss:
		if id == "" {
			notes, err := s.store.ListInboxNotes(ctx)
			if err != nil {
				return err
			}
			if len(notes) == 0 {
				return nil
			}
			if _, err := s.store.db.ExecContext(ctx, `DELETE FROM inbox_notes`); err != nil {
				return err
			}
			events := make([]InboxEvent, 0, len(notes))
			for _, n := range notes {
				events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: n.ID})
			}
			s.inbox.publish(events...)
			return nil
		}
		note, _ := s.store.GetInboxNote(ctx, id)
		res, err := s.store.db.ExecContext(ctx, `DELETE FROM inbox_notes WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			s.inbox.publish(InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
			if note != nil && note.Reason == string(wire.NoticeReasonReminder) && note.SessionID != "" {
				s.dismissFiredReminder(ctx, note.SessionID)
			}
		}
		return nil

	case wire.InboxNoteActionRead, wire.InboxNoteActionUnread:
		if id == "" {
			if action == wire.InboxNoteActionUnread {
				return errf("invalid", "id is required to mark a note unread")
			}
			notes, err := s.store.ListInboxNotes(ctx)
			if err != nil {
				return err
			}
			if _, err := s.store.db.ExecContext(ctx, `UPDATE inbox_notes SET read_at=? WHERE read_at IS NULL`, ts(now)); err != nil {
				return err
			}
			var events []InboxEvent
			for i := range notes {
				if notes[i].ReadAt == nil {
					notes[i].ReadAt = &now
					n := notes[i]
					events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteUpdated, ID: n.ID, Note: &n})
				}
			}
			s.inbox.publish(events...)
			return nil
		}
		note, err := s.store.GetInboxNote(ctx, id)
		if err != nil {
			return err
		}
		if note == nil {
			return errf("not_found", "no such note")
		}
		var val any
		if action == wire.InboxNoteActionRead {
			val = ts(now)
			note.ReadAt = &now
		} else {
			val = nil
			note.ReadAt = nil
		}
		if _, err := s.store.db.ExecContext(ctx, `UPDATE inbox_notes SET read_at=? WHERE id=?`, val, id); err != nil {
			return err
		}
		s.inbox.publish(InboxEvent{Type: wire.InboxEventTypeNoteUpdated, ID: note.ID, Note: note})
		return nil

	default:
		return errf("invalid", "unknown note action %q", action)
	}
}

// MarkSessionUnread sets or clears unread state on one worker session (or clears all unread
// worker sessions when sessionID is empty and unread is false).
func (s *Service) MarkSessionUnread(ctx context.Context, sessionID string, unread bool, upToSeq *int64) error {
	if sessionID == "" {
		if unread {
			return errf("invalid", "sessionId is required to mark unread")
		}
		sessions, err := s.store.Sessions(ctx)
		if err != nil {
			return err
		}
		for _, sess := range sessions {
			if sess.Agent != nil || !sess.Unread {
				continue
			}
			if err := s.markOneSessionUnread(ctx, sess.ID, false, nil); err != nil {
				return err
			}
		}
		return nil
	}
	return s.markOneSessionUnread(ctx, sessionID, unread, upToSeq)
}

func (s *Service) markOneSessionUnread(ctx context.Context, sessionID string, unread bool, upToSeq *int64) error {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess == nil {
		return errf("not_found", "no such session")
	}
	// Named agents do not track unread state yet.
	if sess.Agent != nil {
		return nil
	}
	if !unread {
		if !sess.Unread {
			return nil
		}
		// Guard against a stale mark-read arriving after newer output settled.
		if upToSeq != nil && *upToSeq < sess.UnreadSeq {
			return nil
		}
		sess.Unread = false
		sess.UnreadAt = nil
	} else {
		// Only idle, non-archived worker sessions can be marked unread.
		if sess.ArchivedAt != nil || sess.Status != StatusIdle {
			return nil
		}
		now := time.Now().UTC()
		sess.Unread = true
		sess.UnreadSeq++
		sess.UnreadAt = &now
		if sess.LastMessagePreview == "" {
			sess.LastMessagePreview = s.store.latestReplyPreview(ctx, sess.ID, "")
		}
	}
	// Do not touch UpdatedAt: reading or marking unread is not agent work.
	_, err = s.commit(ctx, Write{Changes: []any{sess}})
	return err
}

// clearSessionNotes removes all notes for sessionID and notifies subscribers.
func (s *Service) clearSessionNotes(ctx context.Context, sessionID string) {
	ids, err := s.store.DeleteSessionInboxNotes(ctx, sessionID)
	if err != nil || len(ids) == 0 {
		return
	}
	events := make([]InboxEvent, 0, len(ids))
	for _, id := range ids {
		events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
	}
	s.inbox.publish(events...)
}

// dismissFiredReminder clears a reminder that has already gone off when its Inbox note is dismissed.
func (s *Service) dismissFiredReminder(ctx context.Context, sessionID string) {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil || sess.Reminder == nil || sess.Reminder.FiredAt == nil {
		return
	}
	sess.Reminder = nil
	_, _ = s.commit(ctx, Write{Changes: []any{sess}})
}

// clearSessionReminderNotes removes reminder notes for sessionID when its reminder is cleared.
func (s *Service) clearSessionReminderNotes(ctx context.Context, sessionID string) {
	rows, err := s.store.db.QueryContext(ctx, `SELECT id FROM inbox_notes WHERE session_id=? AND reason=?`, sessionID, string(wire.NoticeReasonReminder))
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return
	}
	if _, err := s.store.db.ExecContext(ctx, `DELETE FROM inbox_notes WHERE session_id=? AND reason=?`, sessionID, string(wire.NoticeReasonReminder)); err != nil {
		return
	}
	events := make([]InboxEvent, 0, len(ids))
	for _, id := range ids {
		events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
	}
	s.inbox.publish(events...)
}
