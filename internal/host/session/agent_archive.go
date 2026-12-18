package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/agentprompt"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// AgentArchive is the portable record, not a database dump. In particular no grant,
// native session, worktree ownership, queued command or cloud timer token can be imported.
type AgentArchive struct {
	Version         int           `json:"version"`
	ID              string        `json:"id"`
	Profile         AgentSettings `json:"profile"`
	Prompt          string        `json:"prompt"`
	Effort          *string       `json:"effort,omitempty"`
	CreatedAt       time.Time     `json:"createdAt"`
	UpdatedAt       time.Time     `json:"updatedAt"`
	FavoritedAt     *time.Time    `json:"favoritedAt,omitempty"`
	FavoriteCleared bool          `json:"favoriteCleared,omitempty"`
	Timers          agentTimers   `json:"timers"`
	Turns           []*Turn       `json:"turns"`
	Items           []*Item       `json:"items"`
	Requests        []*Request    `json:"requests"`
	ScheduleRuns    []ScheduleRun `json:"scheduleRuns,omitempty"`
	// Questions the agent filed that are still kept, with their history. A host from before
	// questions leaves them out of a backup and ignores them in one.
	Questions []archivedQuestion `json:"questions,omitempty"`
}

type agentTimers struct {
	Schedule  *AgentSchedule   `json:"schedule,omitempty"`
	Schedules []*NamedSchedule `json:"schedules,omitempty"`
	Wakes     []Wake           `json:"wakes,omitempty"`
	Reminder  *Reminder        `json:"reminder,omitempty"`
}

const MaxAgentJSON = 128 << 20

func (s *Service) requireIdle(ctx context.Context, sess *Session) error {
	if sess.ActiveTurnID != nil || sess.PendingRequest != nil || len(sess.BackgroundTasks) != 0 ||
		(sess.Status != StatusIdle && sess.Status != StatusFailed) {
		return errf("conflict", "wait for the agent to finish its work and answer any requests first")
	}
	var busy bool
	err := s.store.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM turns WHERE session_id=? AND status NOT IN ('completed','failed','interrupted')) OR
		EXISTS (SELECT 1 FROM items WHERE session_id=? AND status IN ('running','waiting')) OR
		EXISTS (SELECT 1 FROM requests WHERE session_id=? AND status='pending')`, sess.ID, sess.ID, sess.ID).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return errf("conflict", "wait for queued messages and background work to finish first")
	}
	return nil
}

// BackupAgent takes the same locks in the same order as deleting a named agent.
// The move guard covers the whole snapshot, including chat, favorites and timers
// which can all change without touching the profile revision.
func (s *Service) BackupAgent(ctx context.Context, id, revision string) ([]byte, string, error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if sess == nil || sess.Agent == nil {
		return nil, "", errf("not_found", "choose a named agent")
	}
	if revision != "" && revision != sess.Agent.Revision {
		return nil, "", errf("conflict", "the agent profile changed; reopen the menu before continuing")
	}
	doc, err := s.store.agentDocument(ctx, id)
	if err != nil {
		return nil, "", err
	}
	return s.backupLocked(ctx, sess, doc)
}

func (s *Service) backupLocked(ctx context.Context, sess *Session, doc string) ([]byte, string, error) {
	if err := s.requireIdle(ctx, sess); err != nil {
		return nil, "", err
	}
	_, prompt, ok := strings.Cut(doc, agentprompt.Divider)
	if !ok {
		return nil, "", errf("invalid", "the agent definition is missing its standing prompt")
	}
	id, a := sess.ID, sess.Agent
	if a.PendingTimers {
		return nil, "", errf("conflict", "restore or discard this agent's pending timers first")
	}
	// Bound the allocation before reading large histories, and check the encoded size too.
	var total int64
	if err := s.store.db.QueryRowContext(ctx, `SELECT
		(SELECT coalesce(sum(length(cast(payload AS blob))),0) FROM items WHERE session_id=?) +
		(SELECT coalesce(sum(length(cast(payload AS blob))),0) FROM turns WHERE session_id=?) +
		(SELECT coalesce(sum(length(cast(payload AS blob))),0) FROM requests WHERE session_id=?)`, id, id, id).Scan(&total); err != nil {
		return nil, "", err
	}
	if total > MaxAgentJSON {
		return nil, "", errf("invalid", "this agent exceeds the 128 MiB backup limit")
	}
	ar := AgentArchive{Version: 1, ID: id, Prompt: prompt, Effort: sess.Effort, CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
		FavoritedAt: a.FavoritedAt, FavoriteCleared: a.FavoriteCleared,
		Profile: AgentSettings{Name: *sess.Title, Job: a.Job, IconURL: a.IconURL, IconColor: &a.IconColor, Harness: sess.Harness,
			Revision: a.Revision, Cwd: &sess.Cwd, Mode: sess.Mode, Plan: &sess.Plan, Model: sess.Model}}
	schedule, err := s.store.loadSchedule(ctx, scheduleBySession, id)
	if err != nil {
		return nil, "", err
	}
	if schedule != nil {
		ar.Timers.Schedule = schedule.Schedule
	}
	if named, err := s.store.usesNamedSchedules(ctx, id); err != nil {
		return nil, "", err
	} else if named {
		ar.Version = 2
		ar.ScheduleRuns, err = s.store.archiveScheduleRuns(ctx, id)
		if err != nil {
			return nil, "", err
		}
		ar.Timers.Schedules, err = s.store.namedSchedules(ctx, id)
		if err != nil {
			return nil, "", err
		}
	}
	ar.Timers.Reminder = sess.Reminder
	if ar.Timers.Wakes, err = s.store.wakes(ctx, id); err != nil {
		return nil, "", err
	}
	if ar.Turns, err = s.store.Turns(ctx, id); err != nil {
		return nil, "", err
	}
	if ar.Items, err = s.store.Items(ctx, id, 0, -1); err != nil {
		return nil, "", err
	}
	if ar.Requests, err = s.store.Requests(ctx, id, false); err != nil {
		return nil, "", err
	}
	if ar.Questions, err = s.store.archiveQuestions(ctx, id); err != nil {
		return nil, "", err
	}
	for _, t := range ar.Turns {
		t.NativeID = nil
	}
	for _, i := range ar.Items {
		i.NativeID = nil
	}
	// A backup must pass the same checks as a restore before it leaves this host.
	if err := ar.validate(); err != nil {
		return nil, "", err
	}
	data, err := json.Marshal(ar)
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxAgentJSON {
		return nil, "", errf("invalid", "this agent exceeds the 128 MiB backup limit")
	}
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

type agentImport struct {
	*AgentArchive
	revision string
}

// RestoreAgent only creates. The caller has validated the profile, supplied the local
// working folder and rebuilt the document with this machine's compiled instructions.
func (s *Service) RestoreAgent(ctx context.Context, ar *AgentArchive, home, document, revision string) (*Session, error) {
	if ar.Version == 2 && s.ScheduleMigrationSafe != nil {
		if err := s.ScheduleMigrationSafe(); err != nil {
			return nil, err
		}
	}
	if err := ar.validate(); err != nil {
		return nil, err
	}
	p := ar.Profile
	p.Revision = ""
	return s.saveAgent(ctx, ar.ID, home, p, document, &agentImport{ar, revision})
}

func (ar *AgentArchive) validate() error {
	invalid := errf("invalid", "invalid agent history in this backup")
	if (ar.Version != 1 && ar.Version != 2) || ar.CreatedAt.IsZero() || ar.Profile.Mode == "" || len(body(ar.Profile)) > 64<<10 ||
		len(ar.Prompt) > windowBytes || len(wire.Val(ar.Effort, "")) > 1024 {
		return invalid
	}
	lastTurn := 0
	turns := map[string]bool{}
	for _, t := range ar.Turns {
		if t == nil || t.SessionID != ar.ID || t.ID == "" || t.Ordinal <= lastTurn || int64(t.Ordinal) > 1<<52 || !ended(t.Status) || t.NativeID != nil ||
			turns[t.ID] || (t.ContinuationOf != nil && !turns[*t.ContinuationOf]) || len(body(t)) > MaxItemBody {
			return invalid
		}
		lastTurn = t.Ordinal
		turns[t.ID] = true
	}
	items := map[string]*Item{}
	requestCards := map[string]string{}
	ordinal := 0
	for _, i := range ar.Items {
		if i == nil || i.SessionID != ar.ID || i.ID == "" || i.Ordinal <= ordinal || int64(i.Ordinal) > 1<<52 || !turns[i.TurnID] || !terminal(i.Status) || i.NativeID != nil ||
			items[i.ID] != nil || i.Type == "" || len(i.Body) == 0 || i.Body[0] != '{' || len(i.Body) > MaxItemBody || len(i.ID)+len(i.Type) > 1024 ||
			(i.ParentItemID != nil && items[*i.ParentItemID] == nil) {
			return invalid
		}
		if i.Type == "request" {
			var card struct {
				RequestID string `json:"requestId"`
			}
			if json.Unmarshal(i.Body, &card) != nil || card.RequestID == "" || requestCards[card.RequestID] != "" {
				return invalid
			}
			requestCards[card.RequestID] = i.ID
		}
		ordinal = i.Ordinal
		items[i.ID] = i
	}
	for _, r := range ar.Requests {
		if r == nil || r.SessionID != ar.ID || r.ID == "" || items[r.ItemID] == nil || items[r.ItemID].TurnID != r.TurnID || requestCards[r.ID] != r.ItemID || len(body(r)) > windowBytes ||
			(r.Status != RequestResolved && r.Status != RequestCancelled && r.Status != RequestExpired) {
			return invalid
		}
		delete(requestCards, r.ID)
	}
	if len(requestCards) > 0 {
		return invalid
	}
	if ar.Version == 1 && (len(ar.ScheduleRuns) > 0 || len(ar.Timers.Schedules) > 0) {
		return invalid
	}
	for _, run := range ar.ScheduleRuns {
		if run.ID == "" || run.ScheduleID == "" || run.EndedAt == nil || run.Status == "queued" || run.Status == "running" || (run.TurnID != "" && !turns[run.TurnID]) {
			return invalid
		}
	}
	if !validQuestions(ar.Questions) {
		return invalid
	}
	return ar.Timers.validate()
}

func (ar *agentImport) restore(sess *Session, w *Write) {
	sess.CreatedAt, sess.Effort = ar.CreatedAt, ar.Effort
	a := sess.Agent
	// Reserved by the destination when it accepted the upload, never from the ZIP.
	a.Revision = ar.revision
	a.FavoritedAt, a.FavoriteCleared = ar.FavoritedAt, ar.FavoriteCleared
	for _, t := range ar.Turns {
		a.HistoryThrough = t.Ordinal
		w.Copies = append(w.Copies, t)
	}
	for _, i := range ar.Items {
		w.Copies = append(w.Copies, i)
	}
	for _, r := range ar.Requests {
		w.Copies = append(w.Copies, r)
	}
	if ar.Version == 2 {
		w.namedSchedules = append(w.namedSchedules, &namedScheduleWrite{session: sess.ID, migrate: &NamedSchedule{}})
	}
	w.importedQuestions, w.importedQuestionsFor = ar.Questions, sess.ID
	w.importedRuns = ar.ScheduleRuns
	for i := range w.importedRuns {
		w.importedRuns[i].session = sess.ID
		w.importedRuns[i].token = wire.NewUUID()
	}
	timers := &ar.Timers
	if timers.Schedule != nil || len(timers.Schedules) > 0 || len(timers.Wakes) > 0 || timers.Reminder != nil {
		a.PendingTimers = true
		w.agentTransfer = &agentTransfer{id: sess.ID, hold: timers}
	}
}

func (t *agentTimers) validate() error {
	if len(t.Schedules) > 32 || (len(t.Schedules) > 0 && t.Schedule != nil) {
		return errf("invalid", "invalid schedule list")
	}
	names := map[string]bool{}
	ids := map[string]bool{}
	for _, a := range t.Schedules {
		if a == nil || a.ID == "" || ids[a.ID] {
			return errf("invalid", "invalid schedule id")
		}
		ids[a.ID] = true
		if err := validateNamed(&a.Spec); err != nil {
			return err
		}
		name := strings.ToLower(a.Spec.Name)
		if names[name] {
			return errf("invalid", "duplicate schedule name")
		}
		names[name] = true
		now := time.Now()
		if _, err := nextNamed(&a.Spec, now, intervalAnchor(&a.Spec.AgentSchedule, now)); err != nil {
			return err
		}
	}

	if len(t.Wakes) > maxWakes {
		return errf("invalid", "too many wakes in this backup")
	}
	for _, wake := range t.Wakes {
		if len(wake.Message) > MaxWakeMessage || wake.At.IsZero() {
			return errf("invalid", "invalid wake in this backup")
		}
	}
	if a := t.Schedule; a != nil {
		if len(a.Task) > 64<<10 {
			return errf("invalid", "assignment exceeds 64 KiB")
		}
		now := time.Now()
		if _, err := nextOccurrence(a, now, intervalAnchor(a, now)); err != nil {
			return err
		}
	}
	return nil
}

func intervalAnchor(a *AgentSchedule, now time.Time) *time.Time {
	if a.Kind == "interval" {
		return &now
	}
	return nil
}

// Timers land inert. Losing a connection between copying and removing the source
// can leave two chats, but never two machines carrying out the same assignment.
type agentTransfer struct {
	id          string
	caller      string
	resetNative bool
	hold        *agentTimers
	release     bool
	wakes       []Wake
}

func (c *agentTransfer) apply(ctx context.Context, tx *sql.Tx) error {
	if c.resetNative {
		// Native keys can repeat in the new conversation.
		for _, q := range []string{
			`UPDATE items SET native_id=NULL,payload=json_set(payload,'$.nativeId',NULL) WHERE session_id=? AND native_id IS NOT NULL`,
			`UPDATE turns SET payload=json_set(payload,'$.nativeId',NULL) WHERE session_id=?`,
			`UPDATE requests SET native_id='' WHERE session_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, c.id); err != nil {
				return err
			}
		}
	}
	if c.hold != nil {
		_, err := tx.ExecContext(ctx, "INSERT INTO agent_timer_imports(session_id,payload) VALUES(?,?)", c.id, string(body(c.hold)))
		return err
	}
	if c.release {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_timer_imports WHERE session_id=?", c.id); err != nil {
			return err
		}
		for _, wake := range c.wakes {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES(?,?,?,?,?,?)`, wire.NewUUID(), c.id, wake.ID, ts(wake.At), c.caller, wake.Message); err != nil {
				return err
			}
		}
	}
	return nil
}

// ApplyAgentTimers is an explicit new authorization by the destination's owner.
// Old credentials, caller identities and timer tokens never travel with the ZIP.
func (s *Service) ApplyAgentTimers(ctx context.Context, id, revision string, discard bool, authorizer ...string) (err error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	// wakeMu serializes timer edits and removal. Do not hold the chat lock
	// across the network calls. Re-read the profile before committing.
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil {
		return errf("not_found", "choose a named agent")
	}
	if sess.Agent.Revision != revision {
		return errf("conflict", "the restored agent changed; check its timers")
	}
	if !sess.Agent.PendingTimers {
		return nil
	}
	var t agentTimers
	var data []byte
	if err = s.store.db.QueryRowContext(ctx, "SELECT payload FROM agent_timer_imports WHERE session_id=?", id).Scan(&data); err != nil {
		return err
	}
	if !discard {
		if err = json.Unmarshal(data, &t); err != nil {
			return err
		}
	}
	caller := ""
	if len(authorizer) > 0 {
		caller = authorizer[0]
	}
	c := &agentTransfer{id: id, release: true, caller: caller}
	w := Write{agentTransfer: c}
	var registered []string
	defer func() {
		if err != nil {
			s.withdraw(ctx, registered...)
		}
	}()
	register := func(token string, at time.Time) error {
		if s.ChangeWake == nil {
			return errNoScheduler
		}
		if err := s.ChangeWake(ctx, token, &at); err != nil {
			return err
		}
		registered = append(registered, token)
		return nil
	}
	now := time.Now().UTC()
	if a := t.Schedule; a != nil {
		at, err := nextOccurrence(a, now, intervalAnchor(a, now))
		if err != nil {
			return err
		}
		next := &scheduleRow{session: id, caller: caller, token: wire.NewUUID(), ScheduleState: ScheduleState{Schedule: a, Revision: wire.NewUUID()}}
		if !a.Paused {
			next.NextAt = &at
			if err = register(next.token, at); err != nil {
				return err
			}
		}
		w.schedule = &scheduleChange{id: id, next: next}
	}
	if len(t.Schedules) > 0 {
		if s.ScheduleMigrationSafe != nil {
			if err := s.ScheduleMigrationSafe(); err != nil {
				return err
			}
		}
		for i, a := range t.Schedules {
			at, err := nextNamed(&a.Spec, now, intervalAnchor(&a.Spec.AgentSchedule, now))
			if err != nil {
				return err
			}
			next := &NamedSchedule{ID: a.ID, Spec: a.Spec, Revision: wire.NewUUID(), session: id, token: wire.NewUUID(), caller: caller}
			if !a.Spec.Paused {
				next.NextAt = &at
			}
			change := &namedScheduleWrite{session: id, next: next}
			if i == 0 {
				change.migrate = &NamedSchedule{}
			}
			w.namedSchedules = append(w.namedSchedules, change)
		}
	}
	for _, wake := range t.Wakes {
		if !wake.At.After(now) {
			continue
		}
		wake.ID = wire.NewUUID()
		if err = register(wake.ID, wake.At); err != nil {
			return err
		}
		c.wakes = append(c.wakes, wake)
	}
	if r := t.Reminder; r != nil {
		if r.FiredAt == nil && r.At.After(now) {
			w.reminder = &reminderChange{session: id, token: wire.NewUUID(), at: r.At}
			if err = register(w.reminder.token, r.At); err != nil {
				return err
			}
		} else if r.FiredAt == nil {
			r.FiredAt = &now
		}
	}
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err = s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil || !sess.Agent.PendingTimers || sess.Agent.Revision != revision {
		return errf("conflict", "the restored agent changed during timer activation")
	}
	sess.Reminder = t.Reminder
	sess.Agent.PendingTimers = false
	w.Changes = []any{sess}
	_, err = s.commit(ctx, w)
	if err == nil {
		go s.flushScheduleTimers(context.Background())
	}
	return err
}

func (s *Store) archiveScheduleRuns(ctx context.Context, id string) ([]ScheduleRun, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT payload FROM schedule_runs WHERE session_id=? ORDER BY rowid", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScheduleRun
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r ScheduleRun
		if err = json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PendingAgentTimers is read only; tokens and authorizing principals never leave the host.
func (s *Service) PendingAgentTimers(ctx context.Context, id string) (any, error) {
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return nil, WireError(err)
	}
	if sess == nil || sess.Agent == nil {
		return nil, wire.Errorf(404, "choose a named agent")
	}
	if !sess.Agent.PendingTimers {
		return agentTimers{}, nil
	}
	var raw []byte
	if err := s.store.db.QueryRowContext(ctx, "SELECT payload FROM agent_timer_imports WHERE session_id=?", id).Scan(&raw); err != nil {
		return nil, err
	}
	var timers agentTimers
	if err := json.Unmarshal(raw, &timers); err != nil {
		return nil, err
	}
	return timers, nil
}
