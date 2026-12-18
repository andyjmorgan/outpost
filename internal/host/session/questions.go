package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// QuestionsCapability is advertised by hosts that keep questions from named agents
// (questions.ask, questions.withdraw, questions.list, questions.read, and questions in
// inbox.watch).
const QuestionsCapability = "questions"

// A question's states. Open and snoozed wait for the person; the rest are closed.
const (
	QuestionOpen       = "open"
	QuestionSnoozed    = "snoozed"
	QuestionAnswered   = "answered"
	QuestionDropped    = "dropped"
	QuestionWithdrawn  = "withdrawn"
	QuestionSuperseded = "superseded"
)

// What a question may hold. Retention is the Inbox note's (InboxReadTTL after closing,
// InboxNoteTTL after asking), and so are the caps, counted apart from notes.
const (
	QuestionMaxKeyRunes         = 120
	QuestionMaxResumeBytes      = 4 << 10
	QuestionMinOptions          = 2
	QuestionMaxOptions          = 4
	QuestionMaxParts            = 4
	QuestionMaxIDRunes          = 40
	QuestionMaxLabelRunes       = 80
	QuestionMaxDescriptionRunes = 300
	QuestionMaxHeaderRunes      = 12
	QuestionMaxTextRunes        = 300
	QuestionMaxSupersedes       = 8
)

// The steps of a question's history this version writes.
const (
	questionFiled      = "filed"
	questionUpdated    = "updated"
	questionAlerted    = "alerted"
	questionWithdrawn  = "withdrawn"
	questionSuperseded = "superseded"
)

// InboxQuestionOption is one choice the person may make.
type InboxQuestionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

func (o InboxQuestionOption) wire() wire.QuestionOption {
	return wire.QuestionOption{ID: o.ID, Label: o.Label, Description: wire.Opt(o.Description)}
}

// InboxQuestionPart is one question on a card that holds several.
type InboxQuestionPart struct {
	ID          string                `json:"id"`
	Header      string                `json:"header"`
	Text        string                `json:"text"`
	Options     []InboxQuestionOption `json:"options"`
	Recommended string                `json:"recommended,omitempty"`
	FreeText    bool                  `json:"freeText"`
}

func (p InboxQuestionPart) wire() wire.QuestionPart {
	return wire.QuestionPart{ID: p.ID, Header: p.Header, Text: p.Text, Options: wire.Each(p.Options, InboxQuestionOption.wire),
		Recommended: wire.Opt(p.Recommended), FreeText: wire.Ptr(p.FreeText)}
}

// InboxQuestion is a decision a named agent asked the person for. It is one card: either one
// question (Options) or several that belong together (Parts).
//
// The JSON form is how an agent's backup carries it (AgentArchive), never the wire's.
type InboxQuestion struct {
	ID           string                `json:"id"`
	SessionID    string                `json:"-"`
	Key          string                `json:"key"`
	Revision     int64                 `json:"revision"`
	State        string                `json:"state"`
	Title        string                `json:"title"`
	Body         string                `json:"body,omitempty"`
	Resume       string                `json:"resume,omitempty"`
	Options      []InboxQuestionOption `json:"options"`
	Recommended  string                `json:"recommended,omitempty"`
	FreeText     bool                  `json:"freeText"`
	Parts        []InboxQuestionPart   `json:"questions,omitempty"`
	Message      string                `json:"message,omitempty"`
	SupersededBy string                `json:"supersededBy,omitempty"`
	// Resolution is how the person, or a delegate, closed it: with answered and dropped.
	Resolution *QuestionResolution `json:"resolution,omitempty"`
	// AskedAt is when the decision was first asked for: a question that replaces another
	// under its key keeps the first one's.
	AskedAt   time.Time  `json:"askedAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
	// AskAgainAt is when the person is alerted once more if it still waits; SnoozedUntil is
	// when a snoozed one comes back. Neither is carried by a backup: the cloud timers behind
	// them belong to this machine, so a restored question comes back open with neither.
	AskAgainAt   *time.Time `json:"-"`
	SnoozedUntil *time.Time `json:"-"`
	// timer is the token of the one cloud timer the question holds: its snooze while
	// snoozed, otherwise its time to ask again.
	timer string
	// Delegate is the named agent the person handed the question to. Not carried by a
	// backup: handing over is for one question on one machine.
	Delegate *QuestionDelegate `json:"-"`
}

// due is when the question's cloud timer goes off, or nil with none to wait for.
func (q InboxQuestion) due() *time.Time {
	if q.State == QuestionSnoozed {
		return q.SnoozedUntil
	}
	return q.AskAgainAt
}

// Open reports whether the question still waits for the person.
func (q InboxQuestion) Open() bool { return q.State == QuestionOpen || q.State == QuestionSnoozed }

// wireCard is the question as the person's apps and a list read it: with its body, and never
// with the agent's own resume note.
func (q InboxQuestion) wireCard() wire.Question {
	out := wire.Question{ID: q.ID, SessionID: q.SessionID, Key: q.Key, Revision: q.Revision, State: wire.QuestionState(q.State),
		Title: q.Title, Body: wire.Opt(q.Body), Options: wire.Each(q.Options, InboxQuestionOption.wire), Recommended: wire.Opt(q.Recommended),
		FreeText: q.FreeText, SupersededBy: wire.Opt(q.SupersededBy), AskedAt: wire.Time(q.AskedAt), UpdatedAt: wire.Time(q.UpdatedAt),
		ClosedAt: wire.TimePtr(q.ClosedAt), Resolution: q.Resolution.wire()}
	if q.Open() {
		out.AskAgainAt = wire.TimePtr(q.AskAgainAt)
		out.Delegate = q.Delegate.wire()
	}
	if q.State == QuestionSnoozed {
		out.SnoozedUntil = wire.TimePtr(q.SnoozedUntil)
	}
	if out.Options == nil {
		out.Options = []wire.QuestionOption{}
	}
	if len(q.Parts) > 0 {
		out.Questions = wire.Each(q.Parts, InboxQuestionPart.wire)
	}
	return out
}

// InboxQuestionEvent is one step of a question's history.
type InboxQuestionEvent struct {
	Seq       int64     `json:"seq"`
	At        time.Time `json:"at"`
	Type      string    `json:"type"`
	ActorKind string    `json:"actorKind"`
	ActorID   string    `json:"actorId,omitempty"`
	ActorName string    `json:"actorName,omitempty"`
	Detail    string    `json:"detail,omitempty"`
}

// archivedQuestion is a question with its history, as an agent's backup carries it.
type archivedQuestion struct {
	InboxQuestion
	History []InboxQuestionEvent `json:"history,omitempty"`
}

// maxArchivedSteps bounds one question's history in a backup. A question gains a step only
// when something happens to it, so a real one stays far below this.
const maxArchivedSteps = 500

// valid checks a question read from a backup as one this machine could have kept itself.
func (a archivedQuestion) valid() bool {
	q := a.InboxQuestion
	states := []string{QuestionOpen, QuestionSnoozed, QuestionAnswered, QuestionDropped, QuestionWithdrawn, QuestionSuperseded}
	if q.ID == "" || len(q.ID) > 64 || q.Key == "" || utf8.RuneCountInString(q.Key) > QuestionMaxKeyRunes || q.Revision < 1 ||
		!slices.Contains(states, q.State) || q.Open() != (q.ClosedAt == nil) || q.AskedAt.IsZero() || q.UpdatedAt.IsZero() ||
		q.Title == "" || utf8.RuneCountInString(q.Title) > InboxMaxNoteTitleRunes || len(q.Body) > InboxMaxNoteBodyBytes ||
		len(q.Resume) > QuestionMaxResumeBytes || utf8.RuneCountInString(q.Message) > 200 || len(q.SupersededBy) > 64 ||
		len(a.History) > maxArchivedSteps || !q.Resolution.valid(q) {
		return false
	}
	options := func(opts []InboxQuestionOption) bool {
		if len(opts) < QuestionMinOptions || len(opts) > QuestionMaxOptions {
			return false
		}
		for _, o := range opts {
			if o.ID == "" || utf8.RuneCountInString(o.ID) > QuestionMaxIDRunes || o.Label == "" || utf8.RuneCountInString(o.Label) > QuestionMaxLabelRunes ||
				utf8.RuneCountInString(o.Description) > QuestionMaxDescriptionRunes {
				return false
			}
		}
		return true
	}
	if len(q.Parts) == 0 {
		if !options(q.Options) {
			return false
		}
	} else if len(q.Options) != 0 || len(q.Parts) < 2 || len(q.Parts) > QuestionMaxParts {
		return false
	}
	for _, p := range q.Parts {
		if p.ID == "" || utf8.RuneCountInString(p.ID) > QuestionMaxIDRunes || p.Header == "" || utf8.RuneCountInString(p.Header) > QuestionMaxHeaderRunes ||
			p.Text == "" || utf8.RuneCountInString(p.Text) > QuestionMaxTextRunes || !options(p.Options) {
			return false
		}
	}
	for i, e := range a.History {
		if e.Seq != int64(i+1) || e.At.IsZero() || e.Type == "" || len(e.Type) > 40 || len(e.ActorKind) > 40 || len(e.ActorID) > 256 ||
			len(e.ActorName) > 256 || len(e.Detail) > 1024 {
			return false
		}
	}
	return true
}

// validQuestions checks the questions of a backup: each one, no id twice, at most one open
// under a key, and no more than an agent keeps.
func validQuestions(qs []archivedQuestion) bool {
	if len(qs) > InboxMaxNotesPerSess {
		return false
	}
	ids, open := map[string]bool{}, map[string]bool{}
	for _, q := range qs {
		if !q.valid() || ids[q.ID] || q.Open() && open[q.Key] {
			return false
		}
		ids[q.ID] = true
		if q.Open() {
			open[q.Key] = true
		}
	}
	return true
}

// archiveQuestions is every question a session filed that is still kept, oldest first, each
// with its history.
func (s *Store) archiveQuestions(ctx context.Context, sessionID string) ([]archivedQuestion, error) {
	qs, err := queryQuestions(ctx, s.db, `WHERE session_id=? ORDER BY created_at, rowid`, sessionID)
	if err != nil || len(qs) == 0 {
		return nil, err
	}
	out := make([]archivedQuestion, 0, len(qs))
	for _, q := range qs {
		history, err := s.QuestionEvents(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, archivedQuestion{InboxQuestion: q, History: history})
	}
	return out, nil
}

// restoreQuestions writes a backup's questions for sessionID, in the write that makes it.
func restoreQuestions(ctx context.Context, tx queryer, sessionID string, qs []archivedQuestion) error {
	for _, a := range qs {
		q := a.InboxQuestion
		q.SessionID = sessionID
		// Its snooze and its time to ask again were timers of the machine it came from.
		if q.State == QuestionSnoozed {
			q.State = QuestionOpen
		}
		q.AskAgainAt, q.SnoozedUntil, q.timer = nil, nil, ""
		if q.Options == nil {
			q.Options = []InboxQuestionOption{}
		}
		if err := insertQuestion(ctx, tx, q); err != nil {
			return err
		}
		for _, e := range a.History {
			if _, err := tx.ExecContext(ctx, `INSERT INTO inbox_question_events (question_id, seq, at, type, actor_kind, actor_id, actor_name, detail) VALUES (?,?,?,?,?,?,?,?)`,
				q.ID, e.Seq, ts(e.At), e.Type, e.ActorKind, e.ActorID, e.ActorName, e.Detail); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e InboxQuestionEvent) wire() wire.QuestionEvent {
	return wire.QuestionEvent{Seq: e.Seq, At: wire.Time(e.At), Type: e.Type, ActorKind: e.ActorKind,
		ActorID: wire.Opt(e.ActorID), ActorName: wire.Opt(e.ActorName), Detail: wire.Opt(e.Detail)}
}

// questionActor is who a step of the history is put down to.
type questionActor struct{ Kind, ID, Name string }

const questionSchema = `
CREATE TABLE IF NOT EXISTS inbox_questions (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, key TEXT NOT NULL, revision INTEGER NOT NULL, state TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', resume TEXT NOT NULL DEFAULT '', options TEXT NOT NULL DEFAULT '[]', recommended TEXT NOT NULL DEFAULT '', free_text INTEGER NOT NULL DEFAULT 1, questions TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', ask_again_at TEXT, snoozed_until TEXT, delegate TEXT NOT NULL DEFAULT '', superseded_by TEXT NOT NULL DEFAULT '', resolution TEXT NOT NULL DEFAULT '', timer_token TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, closed_at TEXT);
CREATE UNIQUE INDEX IF NOT EXISTS inbox_questions_open ON inbox_questions (session_id, key) WHERE state IN ('open','snoozed');
CREATE INDEX IF NOT EXISTS inbox_questions_created ON inbox_questions (created_at DESC);
CREATE INDEX IF NOT EXISTS inbox_questions_session ON inbox_questions (session_id, created_at DESC);
CREATE TABLE IF NOT EXISTS inbox_question_events (question_id TEXT NOT NULL, seq INTEGER NOT NULL, at TEXT NOT NULL, type TEXT NOT NULL, actor_kind TEXT NOT NULL, actor_id TEXT NOT NULL DEFAULT '', actor_name TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '', PRIMARY KEY (question_id, seq));
`

const questionColumns = `id, session_id, key, revision, state, title, body, resume, options, recommended, free_text, questions, message, superseded_by, resolution, created_at, updated_at, closed_at, ask_again_at, snoozed_until, timer_token, delegate`

type rowScanner interface{ Scan(dest ...any) error }

func scanQuestion(sc rowScanner) (InboxQuestion, error) {
	var q InboxQuestion
	var options, parts, resolution, created, updated, delegate string
	var closed, askAgain, snoozed sql.NullString
	if err := sc.Scan(&q.ID, &q.SessionID, &q.Key, &q.Revision, &q.State, &q.Title, &q.Body, &q.Resume, &options, &q.Recommended,
		&q.FreeText, &parts, &q.Message, &q.SupersededBy, &resolution, &created, &updated, &closed, &askAgain, &snoozed, &q.timer, &delegate); err != nil {
		return InboxQuestion{}, err
	}
	if delegate != "" {
		if err := json.Unmarshal([]byte(delegate), &q.Delegate); err != nil {
			return InboxQuestion{}, fmt.Errorf("question %s: its delegate: %w", q.ID, err)
		}
	}
	if resolution != "" {
		if err := json.Unmarshal([]byte(resolution), &q.Resolution); err != nil {
			return InboxQuestion{}, fmt.Errorf("question %s: its resolution: %w", q.ID, err)
		}
	}
	if err := json.Unmarshal([]byte(options), &q.Options); err != nil {
		return InboxQuestion{}, fmt.Errorf("question %s: its options: %w", q.ID, err)
	}
	if parts != "" {
		if err := json.Unmarshal([]byte(parts), &q.Parts); err != nil {
			return InboxQuestion{}, fmt.Errorf("question %s: its questions: %w", q.ID, err)
		}
	}
	q.AskedAt, _ = time.Parse(time.RFC3339Nano, created)
	q.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	stamp := func(v sql.NullString) *time.Time {
		if t, err := time.Parse(time.RFC3339Nano, v.String); v.Valid && err == nil {
			return &t
		}
		return nil
	}
	q.ClosedAt, q.AskAgainAt, q.SnoozedUntil = stamp(closed), stamp(askAgain), stamp(snoozed)
	return q, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func queryQuestions(ctx context.Context, db queryer, where string, args ...any) ([]InboxQuestion, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+questionColumns+` FROM inbox_questions `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxQuestion{}
	for rows.Next() {
		q, err := scanQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func insertQuestion(ctx context.Context, db queryer, q InboxQuestion) error {
	options, _ := json.Marshal(q.Options)
	parts := ""
	if len(q.Parts) > 0 {
		raw, _ := json.Marshal(q.Parts)
		parts = string(raw)
	}
	stamp := func(t *time.Time) *string {
		if t == nil {
			return nil
		}
		return ptr(ts(*t))
	}
	resolution := ""
	if q.Resolution != nil {
		raw, _ := json.Marshal(q.Resolution)
		resolution = string(raw)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO inbox_questions (`+questionColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		q.ID, q.SessionID, q.Key, q.Revision, q.State, q.Title, q.Body, q.Resume, string(options), q.Recommended, q.FreeText, parts,
		q.Message, q.SupersededBy, resolution, ts(q.AskedAt), ts(q.UpdatedAt), stamp(q.ClosedAt), stamp(q.AskAgainAt), stamp(q.SnoozedUntil), q.timer, q.Delegate.stored())
	return err
}

func addQuestionEvent(ctx context.Context, db queryer, questionID string, at time.Time, typ string, by questionActor, detail string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO inbox_question_events (question_id, seq, at, type, actor_kind, actor_id, actor_name, detail)
		VALUES (?, (SELECT coalesce(max(seq),0)+1 FROM inbox_question_events WHERE question_id=?), ?,?,?,?,?,?)`,
		questionID, questionID, ts(at), typ, by.Kind, by.ID, by.Name, detail)
	return err
}

// closeQuestion ends an open question in tx and writes the step that says why.
func closeQuestion(ctx context.Context, tx queryer, q *InboxQuestion, state, supersededBy string, by questionActor, now time.Time) error {
	q.State, q.SupersededBy, q.UpdatedAt, q.ClosedAt = state, supersededBy, now, &now
	if _, err := tx.ExecContext(ctx, `UPDATE inbox_questions SET state=?, superseded_by=?, updated_at=?, closed_at=? WHERE id=?`,
		state, supersededBy, ts(now), ts(now), q.ID); err != nil {
		return err
	}
	typ := questionWithdrawn
	if state == QuestionSuperseded {
		typ = questionSuperseded
	}
	return addQuestionEvent(ctx, tx, q.ID, now, typ, by, supersededBy)
}

// questionAsk is what an agent filed, already checked (checkQuestion).
type questionAsk struct {
	Question   InboxQuestion // SessionID, Key, Title, Body, Resume, Options, Recommended, FreeText, Parts, Message
	Supersedes []string
	By         questionActor
	// Timer is the cloud timer registered for Question.AskAgainAt, when it has one.
	Timer string
}

// questionChange is what filing a question did.
type questionChange struct {
	Question InboxQuestion
	// Created: this call opened Question. Updated: it changed what the person sees of one
	// already open.
	Created, Updated bool
	// Closed are the questions this call superseded; Evicted the ids the caps removed.
	Closed  []InboxQuestion
	Evicted []string
	// Timers are the cloud timers this call may have left with no question: each is
	// withdrawn unless an open question still holds it.
	Timers []string
}

// sameAnswers reports whether two questions offer the person the same things to choose: an
// answer always refers to one fixed set of options, so anything else is another question.
func sameAnswers(a, b InboxQuestion) bool {
	if a.FreeText != b.FreeText || !slices.Equal(a.Options, b.Options) || len(a.Parts) != len(b.Parts) {
		return false
	}
	for i := range a.Parts {
		if a.Parts[i].ID != b.Parts[i].ID || a.Parts[i].FreeText != b.Parts[i].FreeText || !slices.Equal(a.Parts[i].Options, b.Parts[i].Options) {
			return false
		}
	}
	return true
}

// sameCard reports whether the person would see the same card, the options aside.
func sameCard(a, b InboxQuestion) bool {
	if a.Title != b.Title || a.Body != b.Body || a.Recommended != b.Recommended {
		return false
	}
	for i := range a.Parts {
		if a.Parts[i].Header != b.Parts[i].Header || a.Parts[i].Text != b.Parts[i].Text || a.Parts[i].Recommended != b.Parts[i].Recommended {
			return false
		}
	}
	return true
}

// AskQuestion files a question, or updates the open one under the same key, in one
// transaction. The key is the dedupe: one open question per session and key.
func (s *Store) AskQuestion(ctx context.Context, in questionAsk, now time.Time) (questionChange, error) {
	now = now.UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return questionChange{}, err
	}
	defer tx.Rollback()
	out := questionChange{Timers: []string{in.Timer}}
	want := in.Question
	if want.AskAgainAt != nil {
		want.timer = in.Timer
	}
	open, err := queryQuestions(ctx, tx, `WHERE session_id=? AND key=? AND state IN ('open','snoozed')`, want.SessionID, want.Key)
	if err != nil {
		return questionChange{}, err
	}
	fresh := func(id string, askedAt time.Time, detail string) error {
		q := want
		q.ID, q.Revision, q.State, q.AskedAt, q.UpdatedAt = id, 1, QuestionOpen, askedAt, now
		if err := insertQuestion(ctx, tx, q); err != nil {
			return err
		}
		out.Question, out.Created = q, true
		return addQuestionEvent(ctx, tx, q.ID, now, questionFiled, in.By, detail)
	}
	switch {
	case len(open) == 0:
		err = fresh(newID("qst"), now, "")
	case !sameAnswers(open[0], want):
		// Other options are another question: the old one closes, and the new one keeps the
		// time the decision was first asked for.
		// The old one closes first: only one question is ever open under a key.
		old, id := open[0], newID("qst")
		if want.AskAgainAt == nil && old.AskAgainAt != nil && old.AskAgainAt.After(now) && old.State == QuestionOpen {
			// The time to ask again belongs to the decision, not to one set of options.
			want.AskAgainAt, want.timer = old.AskAgainAt, old.timer
		}
		if err = closeQuestion(ctx, tx, &old, QuestionSuperseded, id, in.By, now); err == nil {
			err = fresh(id, old.AskedAt, "replaces "+old.ID)
			out.Closed = append(out.Closed, old)
		}
		out.Timers = append(out.Timers, old.timer)
	default:
		q := open[0]
		switch {
		case !sameCard(q, want):
			q.Title, q.Body, q.Resume, q.Recommended, q.Message, q.Parts = want.Title, want.Body, want.Resume, want.Recommended, want.Message, want.Parts
			q.Revision++
			q.UpdatedAt = now
			parts := ""
			if len(q.Parts) > 0 {
				raw, _ := json.Marshal(q.Parts)
				parts = string(raw)
			}
			if _, err = tx.ExecContext(ctx, `UPDATE inbox_questions SET title=?, body=?, resume=?, recommended=?, message=?, questions=?, revision=?, updated_at=? WHERE id=?`,
				q.Title, q.Body, q.Resume, q.Recommended, q.Message, parts, q.Revision, ts(now), q.ID); err == nil {
				err = addQuestionEvent(ctx, tx, q.ID, now, questionUpdated, in.By, "")
			}
			out.Updated = true
		case q.Resume != want.Resume || q.Message != want.Message:
			// The agent's note to itself and the lock-screen line are nothing the card shows:
			// no revision, no step.
			q.Resume, q.Message = want.Resume, want.Message
			_, err = tx.ExecContext(ctx, `UPDATE inbox_questions SET resume=?, message=? WHERE id=?`, q.Resume, q.Message, q.ID)
		}
		if err == nil && want.AskAgainAt != nil && (q.AskAgainAt == nil || !q.AskAgainAt.Equal(*want.AskAgainAt)) {
			// A new time to ask again. A snoozed question keeps its snooze's timer: the new
			// time gets one when the snooze ends.
			q.AskAgainAt = want.AskAgainAt
			if q.State == QuestionOpen {
				out.Timers = append(out.Timers, q.timer)
				q.timer = in.Timer
			}
			_, err = tx.ExecContext(ctx, `UPDATE inbox_questions SET ask_again_at=?, timer_token=? WHERE id=?`, ts(*q.AskAgainAt), q.timer, q.ID)
			out.Updated = true
		}
		out.Question = q
	}
	if err != nil {
		return questionChange{}, err
	}
	for _, key := range in.Supersedes {
		if key == want.Key {
			continue
		}
		others, err := queryQuestions(ctx, tx, `WHERE session_id=? AND key=? AND state IN ('open','snoozed')`, want.SessionID, key)
		if err != nil {
			return questionChange{}, err
		}
		for _, old := range others {
			if err := closeQuestion(ctx, tx, &old, QuestionSuperseded, out.Question.ID, in.By, now); err != nil {
				return questionChange{}, err
			}
			out.Closed = append(out.Closed, old)
			out.Timers = append(out.Timers, old.timer)
		}
	}
	if out.Created {
		if out.Evicted, err = evictQuestions(ctx, tx, want.SessionID, out.Question.ID); err != nil {
			return questionChange{}, err
		}
	}
	return out, tx.Commit()
}

// evictQuestions keeps an agent and the machine within their caps after keep was filed. Closed
// questions go first, then the oldest asked; keep itself never goes.
func evictQuestions(ctx context.Context, tx queryer, sessionID, keep string) ([]string, error) {
	const oldestLast = ` ORDER BY (closed_at IS NULL) DESC, created_at DESC, rowid DESC LIMIT -1 OFFSET ?`
	var evicted []string
	for _, step := range []struct {
		where string
		args  []any
	}{
		{`WHERE session_id=? AND id<>?`, []any{sessionID, keep, InboxMaxNotesPerSess - 1}},
		{`WHERE id<>?`, []any{keep, InboxMaxNotesPerHost - 1}},
	} {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM inbox_questions `+step.where+oldestLast, step.args...)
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
		for _, id := range ids {
			if err := deleteQuestion(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		evicted = append(evicted, ids...)
	}
	return evicted, nil
}

func deleteQuestion(ctx context.Context, tx queryer, id string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM inbox_question_events WHERE question_id=?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM inbox_questions WHERE id=?`, id)
	return err
}

// WithdrawQuestion closes sessionID's own open question, found by id or else by key. changed
// is false for one that was already closed, which is answered as it stands. nil: no such
// question of this session.
func (s *Store) WithdrawQuestion(ctx context.Context, sessionID, id, key string, by questionActor, now time.Time) (q *InboxQuestion, changed bool, err error) {
	now = now.UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var found []InboxQuestion
	if id != "" {
		found, err = queryQuestions(ctx, tx, `WHERE session_id=? AND id=?`, sessionID, id)
	} else {
		found, err = queryQuestions(ctx, tx, `WHERE session_id=? AND key=? AND state IN ('open','snoozed')`, sessionID, key)
	}
	if err != nil || len(found) == 0 {
		return nil, false, err
	}
	q = &found[0]
	if !q.Open() {
		return q, false, nil
	}
	if err := closeQuestion(ctx, tx, q, QuestionWithdrawn, "", by, now); err != nil {
		return nil, false, err
	}
	return q, true, tx.Commit()
}

// ListQuestions returns the questions kept on this machine, newest asked first: every one, or
// with openOnly those still waiting, and with sessionID only that agent's.
func (s *Store) ListQuestions(ctx context.Context, openOnly bool, sessionID string) ([]InboxQuestion, error) {
	var conds []string
	var args []any
	if openOnly {
		conds = append(conds, `state IN ('open','snoozed')`)
	}
	if sessionID != "" {
		conds = append(conds, `session_id=?`)
		args = append(args, sessionID)
	}
	where := ""
	if len(conds) > 0 {
		where = `WHERE ` + strings.Join(conds, ` AND `)
	}
	return queryQuestions(ctx, s.db, where+` ORDER BY created_at DESC, rowid DESC`, args...)
}

// Question loads one question, or nil when there is none.
func (s *Store) Question(ctx context.Context, id string) (*InboxQuestion, error) {
	found, err := queryQuestions(ctx, s.db, `WHERE id=?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// QuestionEvents is a question's history, oldest first.
func (s *Store) QuestionEvents(ctx context.Context, id string) ([]InboxQuestionEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, type, actor_kind, actor_id, actor_name, detail FROM inbox_question_events WHERE question_id=? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxQuestionEvent{}
	for rows.Next() {
		var e InboxQuestionEvent
		var at string
		if err := rows.Scan(&e.Seq, &at, &e.Type, &e.ActorKind, &e.ActorID, &e.ActorName, &e.Detail); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddQuestionEvent appends one step to a question's history.
func (s *Store) AddQuestionEvent(ctx context.Context, id string, at time.Time, typ string, by questionActor, detail string) error {
	return addQuestionEvent(ctx, s.db, id, at.UTC(), typ, by, detail)
}

// PruneQuestions removes the questions retention no longer covers: closed ones closedTTL after
// they closed, and any question, open or not, anyTTL after it was asked. It returns their ids.
func (s *Store) PruneQuestions(ctx context.Context, anyTTL, closedTTL time.Duration, now time.Time) ([]string, error) {
	var conds []string
	var args []any
	if anyTTL > 0 {
		conds = append(conds, `created_at < ?`)
		args = append(args, ts(now.Add(-anyTTL)))
	}
	if closedTTL > 0 {
		conds = append(conds, `(closed_at IS NOT NULL AND closed_at < ?)`)
		args = append(args, ts(now.Add(-closedTTL)))
	}
	if len(conds) == 0 {
		return nil, nil
	}
	return s.removeQuestions(ctx, `WHERE `+strings.Join(conds, ` OR `), args...)
}

// removeQuestions deletes the questions a condition picks, with their history.
func (s *Store) removeQuestions(ctx context.Context, where string, args ...any) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := questionIDs(ctx, tx, where, args...)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	for _, id := range ids {
		if err := deleteQuestion(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

func questionIDs(ctx context.Context, db queryer, where string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM inbox_questions `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SessionQuestionIDs is every question a session filed that is still kept.
func (s *Store) SessionQuestionIDs(ctx context.Context, sessionID string) ([]string, error) {
	return questionIDs(ctx, s.db, `WHERE session_id=?`, sessionID)
}

// checkedText trims s and refuses one that is empty (unless optional) or longer than max runes.
func checkedText(name, s string, max int, optional bool) (string, error) {
	s = strings.TrimSpace(s)
	switch n := utf8.RuneCountInString(s); {
	case n == 0 && !optional:
		return "", errf("invalid", "%s is required", name)
	case n > max:
		return "", errf("invalid", "%s must be at most %d characters", name, max)
	}
	return s, nil
}

// checkOptions checks one question's choices and its recommendation.
func checkOptions(where string, in []wire.QuestionOption, recommended *string) ([]InboxQuestionOption, string, error) {
	if len(in) < QuestionMinOptions || len(in) > QuestionMaxOptions {
		return nil, "", errf("invalid", "%s needs %d to %d options", where, QuestionMinOptions, QuestionMaxOptions)
	}
	out := make([]InboxQuestionOption, 0, len(in))
	seen := map[string]bool{}
	for _, o := range in {
		id, err := checkedText(where+": an option's id", o.ID, QuestionMaxIDRunes, false)
		if err != nil {
			return nil, "", err
		}
		if seen[id] {
			return nil, "", errf("invalid", "%s has two options with the id %q", where, id)
		}
		seen[id] = true
		label, err := checkedText(where+": the label of option "+id, o.Label, QuestionMaxLabelRunes, false)
		if err != nil {
			return nil, "", err
		}
		desc, err := checkedText(where+": the description of option "+id, wire.Val(o.Description, ""), QuestionMaxDescriptionRunes, true)
		if err != nil {
			return nil, "", err
		}
		out = append(out, InboxQuestionOption{ID: id, Label: label, Description: desc})
	}
	rec := strings.TrimSpace(wire.Val(recommended, ""))
	if rec != "" && !seen[rec] {
		return nil, "", errf("invalid", "%s: recommended must be one of its option ids", where)
	}
	return out, rec, nil
}

// checkQuestion turns what an agent sent into a question, or says what is wrong with it.
func checkQuestion(p *wire.QuestionsAskParams) (InboxQuestion, []string, error) {
	var q InboxQuestion
	var err error
	if q.Key, err = checkedText("key", p.Key, QuestionMaxKeyRunes, false); err != nil {
		return q, nil, err
	}
	if q.Title, err = checkedText("title", p.Title, InboxMaxNoteTitleRunes, false); err != nil {
		return q, nil, err
	}
	q.Body = strings.TrimSpace(wire.Val(p.Body, ""))
	if len(q.Body) > InboxMaxNoteBodyBytes {
		return q, nil, errf("invalid", "body must be at most 32 KiB")
	}
	q.Resume = strings.TrimSpace(wire.Val(p.Resume, ""))
	if len(q.Resume) > QuestionMaxResumeBytes {
		return q, nil, errf("invalid", "resume must be at most 4 KiB")
	}
	if err := wire.ValidatePushMessage(p.Message); err != nil {
		return q, nil, errf("invalid", "%v", err)
	}
	q.Message = wire.Val(p.Message, "")
	switch {
	case len(p.Questions) > 0:
		if len(p.Options) > 0 || p.Recommended != nil || p.FreeText != nil {
			return q, nil, errf("invalid", "send either options (one question) or questions (several), not both")
		}
		if len(p.Questions) < 2 || len(p.Questions) > QuestionMaxParts {
			return q, nil, errf("invalid", "questions takes 2 to %d; one question goes in options", QuestionMaxParts)
		}
		seen := map[string]bool{}
		for i, part := range p.Questions {
			where := fmt.Sprintf("question %d", i+1)
			var out InboxQuestionPart
			if out.ID, err = checkedText(where+": id", part.ID, QuestionMaxIDRunes, false); err != nil {
				return q, nil, err
			}
			if seen[out.ID] {
				return q, nil, errf("invalid", "two questions have the id %q", out.ID)
			}
			seen[out.ID] = true
			if out.Header, err = checkedText(where+": header", part.Header, QuestionMaxHeaderRunes, false); err != nil {
				return q, nil, err
			}
			if out.Text, err = checkedText(where+": text", part.Text, QuestionMaxTextRunes, false); err != nil {
				return q, nil, err
			}
			if out.Options, out.Recommended, err = checkOptions(where, part.Options, part.Recommended); err != nil {
				return q, nil, err
			}
			out.FreeText = wire.Val(part.FreeText, true)
			q.Parts = append(q.Parts, out)
		}
		q.Options, q.FreeText = []InboxQuestionOption{}, true
	default:
		if q.Options, q.Recommended, err = checkOptions("the question", p.Options, p.Recommended); err != nil {
			return q, nil, err
		}
		q.FreeText = wire.Val(p.FreeText, true)
	}
	if len(p.Supersedes) > QuestionMaxSupersedes {
		return q, nil, errf("invalid", "supersedes takes at most %d keys", QuestionMaxSupersedes)
	}
	var supersedes []string
	for _, key := range p.Supersedes {
		if key = strings.TrimSpace(key); key != "" && !slices.Contains(supersedes, key) {
			supersedes = append(supersedes, key)
		}
	}
	if p.AskAgainAfter != nil {
		at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*p.AskAgainAfter))
		if err != nil {
			return q, nil, errf("invalid", "askAgainAfter must be a time, such as 2026-12-20T09:00:00Z")
		}
		if !at.After(time.Now()) {
			return q, nil, errf("invalid", "askAgainAfter must be in the future")
		}
		q.AskAgainAt = ptr(at.UTC())
	}
	return q, supersedes, nil
}

// QuestionAlert is a filed question for the owner's devices. Only Message may leave this
// machine; Title and Body stay in its Inbox.
type QuestionAlert struct {
	SessionID  string
	QuestionID string
	Message    string
	Title      string
	Body       string
}

// questionNote is the question as an Inbox note's body: what it asks and what may be chosen.
// Until the apps draw questions as cards of their own, this is where the person reads one.
func questionNote(q InboxQuestion) string {
	var b strings.Builder
	if q.Body != "" {
		b.WriteString(q.Body)
		b.WriteString("\n\n")
	}
	options := func(opts []InboxQuestionOption, recommended string) {
		for i, o := range opts {
			fmt.Fprintf(&b, "%d. **%s**", i+1, o.Label)
			if o.ID == recommended {
				b.WriteString(" (recommended)")
			}
			if o.Description != "" {
				b.WriteString(": " + o.Description)
			}
			b.WriteString("\n")
		}
	}
	if len(q.Parts) == 0 {
		options(q.Options, q.Recommended)
	}
	for _, p := range q.Parts {
		fmt.Fprintf(&b, "**%s**\n\n", p.Text)
		options(p.Options, p.Recommended)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// asker checks a call came from a named agent's own permanent chat on this machine: the
// session is the one outpost-local attributes the calling process to, never an argument.
func (s *Service) asker(ctx context.Context, caller rpc.Caller) (*Session, error) {
	if caller.Kind != rpc.CallerLocal || caller.SessionID == "" {
		return nil, errf("forbidden", "only a named agent on this machine files or withdraws a question, through outpost-local")
	}
	if s.Questions != nil && !s.Questions() {
		return nil, errf("forbidden", "Inbox is not turned on for this account")
	}
	sess, err := s.store.Session(ctx, caller.SessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || sess.Agent == nil {
		return nil, errf("forbidden", "only a named agent's permanent chat files a question; in another session use notify_operator")
	}
	return sess, nil
}

func agentActor(sess *Session) questionActor {
	return questionActor{Kind: "agent", ID: sess.ID, Name: wire.Val(sess.Title, "")}
}

func askResult(q InboxQuestion, created bool) wire.QuestionsAskResult {
	return wire.QuestionsAskResult{ID: q.ID, Key: q.Key, State: wire.QuestionState(q.State), Revision: q.Revision, Created: created}
}

func questionEvent(typ wire.InboxEventType, q InboxQuestion) InboxEvent {
	return InboxEvent{Type: typ, ID: q.ID, Question: &q}
}

func questionsRemoved(ids []string) []InboxEvent {
	events := make([]InboxEvent, 0, len(ids))
	for _, id := range ids {
		events = append(events, InboxEvent{Type: wire.InboxEventTypeQuestionRemoved, ID: id})
	}
	return events
}

// AskQuestion files a named agent's question for the person, or updates its open one with the
// same key, and alerts the person about one newly opened.
func (s *Service) AskQuestion(ctx context.Context, caller rpc.Caller, p *wire.QuestionsAskParams) (wire.QuestionsAskResult, error) {
	sess, err := s.asker(ctx, caller)
	if err != nil {
		return wire.QuestionsAskResult{}, err
	}
	alert := wire.Val(p.Alert, "now")
	if alert != "now" && alert != "none" {
		return wire.QuestionsAskResult{}, errf("invalid", "alert must be now or none")
	}
	q, supersedes, err := checkQuestion(p)
	if err != nil {
		return wire.QuestionsAskResult{}, err
	}
	q.SessionID = sess.ID
	by := agentActor(sess)
	// The cloud timer is registered before the question is written, as a reminder's is, and
	// withdrawn again if nothing ends up holding it.
	timer := ""
	if q.AskAgainAt != nil {
		if s.ChangeWake == nil {
			return wire.QuestionsAskResult{}, errNoScheduler
		}
		s.wakeMu.Lock()
		defer s.wakeMu.Unlock()
		timer = wire.NewUUID()
		if err := s.ChangeWake(ctx, timer, q.AskAgainAt); err != nil {
			return wire.QuestionsAskResult{}, err
		}
	}
	change, err := s.store.AskQuestion(ctx, questionAsk{Question: q, Supersedes: supersedes, By: by, Timer: timer}, time.Now())
	if err != nil {
		s.withdraw(ctx, timer)
		return wire.QuestionsAskResult{}, err
	}
	s.withdrawUnheld(ctx, change.Timers...)
	var events []InboxEvent
	switch {
	case change.Created:
		events = append(events, questionEvent(wire.InboxEventTypeQuestionAdded, change.Question))
	case change.Updated:
		events = append(events, questionEvent(wire.InboxEventTypeQuestionUpdated, change.Question))
	}
	gone := append([]string{}, change.Evicted...)
	for _, old := range change.Closed {
		events = append(events, questionEvent(wire.InboxEventTypeQuestionUpdated, old))
		gone = append(gone, old.ID)
	}
	s.inbox.publish(append(events, questionsRemoved(change.Evicted)...)...)
	s.dropQuestionNotes(gone...)
	// Only a question newly opened alerts. One updated in place does not: nothing waits on a
	// question, so it never nags.
	if change.Created && alert == "now" {
		s.alertQuestion(ctx, change.Question)
	}
	return askResult(change.Question, change.Created), nil
}

// WithdrawQuestion closes the calling agent's own open question, by id or by key.
func (s *Service) WithdrawQuestion(ctx context.Context, caller rpc.Caller, p *wire.QuestionsWithdrawParams) (wire.QuestionsAskResult, error) {
	sess, err := s.asker(ctx, caller)
	if err != nil {
		return wire.QuestionsAskResult{}, err
	}
	id, key := strings.TrimSpace(wire.Val(p.ID, "")), strings.TrimSpace(wire.Val(p.Key, ""))
	if id == "" && key == "" {
		return wire.QuestionsAskResult{}, errf("invalid", "give the question's id or its key")
	}
	q, changed, err := s.store.WithdrawQuestion(ctx, sess.ID, id, key, agentActor(sess), time.Now())
	if err != nil {
		return wire.QuestionsAskResult{}, err
	}
	if q == nil {
		return wire.QuestionsAskResult{}, errf("not_found", "this agent has no such open question")
	}
	if changed {
		s.inbox.publish(questionEvent(wire.InboxEventTypeQuestionUpdated, *q))
		s.dropQuestionNotes(q.ID)
		s.withdrawUnheld(ctx, q.timer)
	}
	return askResult(*q, false), nil
}

// agentNames is the name of each session that asked one of qs.
func (s *Service) agentNames(ctx context.Context, qs []InboxQuestion) map[string]string {
	names := map[string]string{}
	for _, q := range qs {
		if _, ok := names[q.SessionID]; ok {
			continue
		}
		names[q.SessionID] = ""
		if sess, err := s.store.Session(ctx, q.SessionID); err == nil && sess != nil {
			names[q.SessionID] = wire.Val(sess.Title, "")
		}
	}
	return names
}

// ListQuestions is questions.list: the questions kept here without body, resume or history.
func (s *Service) ListQuestions(ctx context.Context, p *wire.QuestionsListParams) (wire.QuestionsListResult, error) {
	state, sessionID := wire.Val(p.State, "open"), wire.Val(p.SessionID, "")
	if state != "open" && state != "all" {
		return wire.QuestionsListResult{}, errf("invalid", "state must be open or all")
	}
	qs, err := s.store.ListQuestions(ctx, state == "open", sessionID)
	if err != nil {
		return wire.QuestionsListResult{}, err
	}
	names := s.agentNames(ctx, qs)
	out := wire.QuestionsListResult{Questions: make([]wire.Question, 0, len(qs))}
	for _, q := range qs {
		w := q.wireCard()
		w.Body, w.AgentName = nil, wire.Opt(names[q.SessionID])
		out.Questions = append(out.Questions, w)
	}
	return out, nil
}

// ReadQuestion is questions.read: one question in full. Its resume note is the asking agent's
// own, so only that session reads it.
func (s *Service) ReadQuestion(ctx context.Context, caller rpc.Caller, id string) (wire.Question, error) {
	q, err := s.store.Question(ctx, strings.TrimSpace(id))
	if err != nil {
		return wire.Question{}, err
	}
	if q == nil {
		return wire.Question{}, errf("not_found", "no such question")
	}
	history, err := s.store.QuestionEvents(ctx, q.ID)
	if err != nil {
		return wire.Question{}, err
	}
	out := q.wireCard()
	out.AgentName = wire.Opt(s.agentNames(ctx, []InboxQuestion{*q})[q.SessionID])
	out.History = wire.Each(history, InboxQuestionEvent.wire)
	if caller.Kind == rpc.CallerLocal && caller.SessionID != "" && caller.SessionID == q.SessionID {
		out.Resume = wire.Opt(q.Resume)
	}
	return out, nil
}

// registerQuestions adds the question methods to a router.
func (s *Service) registerQuestions(r *rpc.Router) {
	r.Handle(wire.MethodQuestionsAsk, rpc.Typed(func(c *rpc.Call, p *wire.QuestionsAskParams) (any, error) {
		out, err := s.AskQuestion(c.Ctx, c.Caller, p)
		if err != nil {
			return nil, WireError(err)
		}
		return out, nil
	}), false)
	r.Handle(wire.MethodQuestionsWithdraw, rpc.Typed(func(c *rpc.Call, p *wire.QuestionsWithdrawParams) (any, error) {
		out, err := s.WithdrawQuestion(c.Ctx, c.Caller, p)
		if err != nil {
			return nil, WireError(err)
		}
		return out, nil
	}), false)
	r.Handle(wire.MethodQuestionsList, rpc.Typed(func(c *rpc.Call, p *wire.QuestionsListParams) (any, error) {
		out, err := s.ListQuestions(c.Ctx, p)
		if err != nil {
			return nil, WireError(err)
		}
		return out, nil
	}), false)
	r.Handle(wire.MethodQuestionsRead, rpc.Typed(func(c *rpc.Call, p *wire.QuestionsReadParams) (any, error) {
		out, err := s.ReadQuestion(c.Ctx, c.Caller, p.ID)
		if err != nil {
			return nil, WireError(err)
		}
		return out, nil
	}), false)
}

// questionsGone tells subscribers the questions of a session that was deleted are gone. ids
// is what the session held just before (SessionQuestionIDs).
func (s *Service) questionsGone(ids []string) {
	s.inbox.publish(questionsRemoved(ids)...)
	s.dropQuestionNotes(ids...)
}

// questionIDPrefix starts every question's id. The note a question's alert leaves in Inbox is
// kept under the same id, which is how the two are told to belong together.
const questionIDPrefix = "qst_"

// questionOfNote is the question a note stands for, or "".
func questionOfNote(noteID string) string {
	if strings.HasPrefix(noteID, questionIDPrefix) {
		return noteID
	}
	return ""
}

// dropQuestionNotes removes the notes left for questions that have closed or gone: there is
// nothing left to answer.
func (s *Service) dropQuestionNotes(ids ...string) {
	for _, id := range ids {
		if err := s.UpdateInboxNote(context.Background(), id, wire.InboxNoteActionDismiss); err != nil {
			s.Logf("questions: removing the note for %s: %v", id, err)
		}
	}
}
