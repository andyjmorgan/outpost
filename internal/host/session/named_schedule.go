package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const namedScheduleSchema = `
CREATE TABLE IF NOT EXISTS named_schedule_agents (session_id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS named_schedules (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, token TEXT UNIQUE NOT NULL, caller TEXT NOT NULL, definition TEXT NOT NULL, due_at TEXT NOT NULL, revision TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS named_schedules_session ON named_schedules(session_id);
CREATE TABLE IF NOT EXISTS schedule_runs (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, schedule_id TEXT NOT NULL, token TEXT UNIQUE NOT NULL, turn_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, caller TEXT NOT NULL DEFAULT '', payload TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS schedule_runs_schedule ON schedule_runs(session_id,schedule_id,id DESC);
CREATE INDEX IF NOT EXISTS schedule_runs_turn ON schedule_runs(turn_id);
CREATE TABLE IF NOT EXISTS schedule_commands (session_id TEXT NOT NULL, caller TEXT NOT NULL, request_id TEXT NOT NULL, digest TEXT NOT NULL, result TEXT NOT NULL, PRIMARY KEY(session_id,caller,request_id));
CREATE TABLE IF NOT EXISTS schedule_audit (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, schedule_id TEXT NOT NULL, actor TEXT NOT NULL, changed_at TEXT NOT NULL, action TEXT NOT NULL, fields TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS schedule_timer_outbox (token TEXT PRIMARY KEY, due_at TEXT NOT NULL);
`

// NamedScheduleSpec is deliberately separate from the legacy schedule representation.
type NamedScheduleSpec struct {
	AgentSchedule
	Name    string `json:"name"`
	WhenDue string `json:"whenDue"`
	Day     int    `json:"day,omitempty"` // Sunday = 0
}
type RunSummary struct {
	ID     string    `json:"id"`
	Status string    `json:"status"`
	DueAt  time.Time `json:"dueAt"`
	Reason string    `json:"reason,omitempty"`
}
type NamedSchedule struct {
	LatestRun              *RunSummary       `json:"latestRun,omitempty"`
	ID                     string            `json:"id"`
	Spec                   NamedScheduleSpec `json:"spec"`
	Revision               string            `json:"revision"`
	NextAt                 *time.Time        `json:"nextAt,omitempty"`
	session, token, caller string
}
type ScheduleRun struct {
	ID                 string            `json:"id"`
	ScheduleID         string            `json:"scheduleId"`
	Name               string            `json:"name"`
	Spec               NamedScheduleSpec `json:"spec"`
	DefinitionRevision string            `json:"definitionRevision"`
	DueAt              time.Time         `json:"dueAt"`
	RegisteredAt       time.Time         `json:"registeredAt"`
	AdmittedAt         time.Time         `json:"admittedAt"`
	StartedAt          *time.Time        `json:"startedAt,omitempty"`
	EndedAt            *time.Time        `json:"endedAt,omitempty"`
	Missed             int64             `json:"missed"`
	Status             string            `json:"status"`
	Reason             string            `json:"reason,omitempty"`
	TurnID             string            `json:"turnId,omitempty"`
	Revision           string            `json:"revision"`
	session, token     string
	caller             string
}

type scheduleMutation struct {
	SessionID string          `json:"sessionId"`
	ID        string          `json:"id,omitempty"`
	Revision  string          `json:"revision,omitempty"`
	RequestID string          `json:"requestId"`
	Spec      json.RawMessage `json:"spec,omitempty"`
	Patch     json.RawMessage `json:"patch,omitempty"`
}

type namedScheduleWrite struct {
	session, previous string
	expectedRevision  string
	next              *NamedSchedule
	removeID          string
	migrate           *NamedSchedule
	command           *scheduleCommand
	run               *ScheduleRun
	updateRun         *ScheduleRun
}
type scheduleCommand struct {
	caller, id, digest string
	result             json.RawMessage
	scheduleID, action string
	fields             []string
	at                 time.Time
}

func (c *namedScheduleWrite) apply(ctx context.Context, tx *sql.Tx) error {
	if c.migrate != nil {
		// Closing legacy writes is permanent, even when the last named schedule is removed.
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO named_schedule_agents VALUES(?)", c.session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version=2"); err != nil {
			return err
		}
		if c.migrate.ID != "" {
			if err := putNamedSchedule(ctx, tx, c.migrate); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_schedules WHERE session_id=?", c.session); err != nil {
			return err
		}
	}
	if c.previous != "" {
		id := c.removeID
		if c.next != nil {
			id = c.next.ID
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM named_schedules WHERE session_id=? AND id=? AND token=? AND (?='' OR revision=?)", c.session, id, c.previous, c.expectedRevision, c.expectedRevision)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return errf("conflict", "this schedule changed; reload it")
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO schedule_timer_outbox VALUES(?,'')", c.previous); err != nil {
			return err
		}
	}
	if c.next != nil {
		if err := putNamedSchedule(ctx, tx, c.next); err != nil {
			return err
		}
		stamp := ""
		if c.next.NextAt != nil {
			stamp = ts(*c.next.NextAt)
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO schedule_timer_outbox VALUES(?,?)", c.next.token, stamp); err != nil {
			return err
		}
	}
	if r := c.run; r != nil {
		if _, err := tx.ExecContext(ctx, "INSERT INTO schedule_runs(id,session_id,schedule_id,token,turn_id,status,caller,payload) VALUES(?,?,?,?,?,?,?,?)", r.ID, r.session, r.ScheduleID, r.token, r.TurnID, r.Status, r.caller, string(body(r))); err != nil {
			return err
		}
	}
	if r := c.updateRun; r != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE schedule_runs SET status=?,payload=? WHERE id=?", r.Status, string(body(r)), r.ID); err != nil {
			return err
		}
	}
	if c.command != nil {
		q := c.command
		if _, err := tx.ExecContext(ctx, "INSERT INTO schedule_commands VALUES(?,?,?,?,?)", c.session, q.caller, q.id, q.digest, string(q.result)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO schedule_audit VALUES(?,?,?,?,?,?,?)", wire.NewUUID(), c.session, q.scheduleID, q.caller, ts(q.at), q.action, string(body(q.fields)))
		return err
	}
	return nil
}
func putNamedSchedule(ctx context.Context, tx *sql.Tx, a *NamedSchedule) error {
	rows, err := tx.QueryContext(ctx, "SELECT definition FROM named_schedules WHERE session_id=?", a.session)
	if err != nil {
		return err
	}
	count := 0
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var other NamedScheduleSpec
		if err := json.Unmarshal(raw, &other); err != nil {
			rows.Close()
			return err
		}
		if strings.EqualFold(other.Name, a.Spec.Name) {
			rows.Close()
			return errf("conflict", "another schedule has that name")
		}
		count++
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if count >= 32 {
		return errf("conflict", "this agent already has 32 schedules")
	}
	stamp := ""
	if a.NextAt != nil {
		stamp = ts(*a.NextAt)
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO named_schedules VALUES(?,?,?,?,?,?,?)", a.ID, a.session, a.token, a.caller, string(body(a.Spec)), stamp, a.Revision)
	return err
}
func scanNamedSchedule(rows interface{ Scan(...any) error }) (*NamedSchedule, error) {
	a := &NamedSchedule{}
	var raw []byte
	var stamp string
	if err := rows.Scan(&a.ID, &a.session, &a.token, &a.caller, &raw, &stamp, &a.Revision); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &a.Spec); err != nil {
		return nil, err
	}
	if stamp != "" {
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, err
		}
		a.NextAt = &t
	}
	return a, nil
}
func (s *Store) namedSchedules(ctx context.Context, id string) ([]*NamedSchedule, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,session_id,token,caller,definition,due_at,revision FROM named_schedules WHERE session_id=? ORDER BY id", id)
	if err != nil {
		return nil, err
	}
	out := []*NamedSchedule{}
	for rows.Next() {
		a, err := scanNamedSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		old, err := s.loadSchedule(ctx, scheduleBySession, id)
		if err != nil {
			return nil, err
		}
		if old != nil {
			out = append(out, legacyNamedSchedule(old))
		}
	}
	for _, a := range out {
		var raw []byte
		err := s.db.QueryRowContext(ctx, "SELECT payload FROM schedule_runs WHERE session_id=? AND schedule_id=? ORDER BY rowid DESC LIMIT 1", id, a.ID).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			var r ScheduleRun
			if err = json.Unmarshal(raw, &r); err != nil {
				return nil, err
			}
			a.LatestRun = &RunSummary{ID: r.ID, Status: r.Status, DueAt: r.DueAt, Reason: r.Reason}
		}
	}
	return out, nil
}
func legacyNamedSchedule(r *scheduleRow) *NamedSchedule {
	sum := sha256.Sum256([]byte(r.session))
	return &NamedSchedule{ID: fmt.Sprintf("sch_%x", sum[:16]), Spec: NamedScheduleSpec{AgentSchedule: *r.Schedule, Name: "Schedule", WhenDue: "wait"}, Revision: r.Revision, NextAt: r.NextAt, session: r.session, token: r.token, caller: r.caller}
}
func (s *Store) usesNamedSchedules(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM named_schedule_agents WHERE session_id=?", id).Scan(&n)
	return n != 0, err
}
func strictJSON(raw []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return errf("invalid", "invalid schedule: %v", err)
	}
	if d.Decode(new(any)) != io.EOF {
		return errf("invalid", "invalid schedule JSON")
	}
	return nil
}
func nextNamed(a *NamedScheduleSpec, now time.Time, previous *time.Time) (time.Time, error) {
	if a.Kind != "weekly" {
		if a.Day != 0 {
			return time.Time{}, errf("invalid", "day is only valid for a weekly schedule")
		}
		return nextOccurrence(&a.AgentSchedule, now, previous)
	}
	if a.Day < 0 || a.Day > 6 {
		return time.Time{}, errf("invalid", "choose a weekday from 0 (Sunday) to 6")
	}
	daily := a.AgentSchedule
	daily.Kind = "daily"
	// A skipped DST occurrence can leave two weeks between weekly runs.
	for i := 0; i < 16; i++ {
		at, err := nextOccurrence(&daily, now, previous)
		if err != nil {
			return at, err
		}
		loc, _ := time.LoadLocation(a.Zone)
		if int(at.In(loc).Weekday()) == a.Day {
			return at, nil
		}
		now = at
		previous = &at
	}
	return time.Time{}, errf("invalid", "no next weekly occurrence")
}
func validateNamed(a *NamedScheduleSpec) error {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" || utf8.RuneCountInString(a.Name) > 80 || !utf8.ValidString(a.Name) || strings.ContainsAny(a.Name, "\r\n") {
		return errf("invalid", "choose a schedule name of 1–80 characters")
	}
	if a.WhenDue != "wait" && a.WhenDue != "skip" {
		return errf("invalid", "choose Wait or Skip if busy; separate checks are not available")
	}
	if len(a.Task) > 64<<10 {
		return errf("invalid", "assignment exceeds 64 KiB")
	}
	return nil
}

// mutateSchedule serializes definitions with timer admission, then uses the session lock to
// cancel unstarted turns in the same commit. Relay writes follow the durable transaction.
func (s *Service) mutateSchedule(ctx context.Context, action string, p scheduleMutation, caller string) (json.RawMessage, error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if p.RequestID == "" || len(p.RequestID) > 128 {
		return nil, errf("invalid", "pass a requestId of at most 128 characters")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(append([]byte(action), body(p)...)))
	var priorDigest string
	var result json.RawMessage
	var savedResult string
	err := s.store.db.QueryRowContext(ctx, "SELECT digest,result FROM schedule_commands WHERE session_id=? AND caller=? AND request_id=?", p.SessionID, caller, p.RequestID).Scan(&priorDigest, &savedResult)
	if err == nil {
		if digest != priorDigest {
			return nil, errf("conflict", "requestId was used for a different change")
		}
		return json.RawMessage(savedResult), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if s.MultipleAgentSchedules != nil && !s.MultipleAgentSchedules() && action != "delete" {
		var patch map[string]any
		if action != "update" || json.Unmarshal(p.Patch, &patch) != nil || len(patch) != 1 || patch["paused"] != true {
			return nil, errf("forbidden", "enable Named schedules in Preferences → Labs to configure schedules")
		}
	}
	l := s.session(p.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, p.SessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || sess.Agent == nil {
		return nil, errf("not_found", "choose a named agent")
	}
	if sess.Agent.PendingTimers {
		return nil, errf("conflict", "restore or discard imported timers first")
	}
	list, err := s.store.namedSchedules(ctx, p.SessionID)
	if err != nil {
		return nil, err
	}
	var old *NamedSchedule
	for _, a := range list {
		if a.ID == p.ID {
			old = a
		}
	}
	if action != "create" && (old == nil || p.Revision == "" || p.Revision != old.Revision) {
		return nil, errf("conflict", "this schedule changed; reload it")
	}
	c := &namedScheduleWrite{session: p.SessionID, expectedRevision: p.Revision}
	w := Write{namedSchedule: c}
	migrated, err := s.store.usesNamedSchedules(ctx, p.SessionID)
	if err != nil {
		return nil, err
	}
	if !migrated {
		if s.ScheduleMigrationSafe != nil {
			if err := s.ScheduleMigrationSafe(); err != nil {
				return nil, err
			}
		}
		c.migrate = &NamedSchedule{}
		if len(list) > 0 {
			c.migrate = list[0]
		}
	}
	now := time.Now().UTC()
	if action == "delete" {
		c.previous = old.token
		c.removeID = old.ID
		result = body(map[string]any{"id": old.ID, "removed": true})
	} else {
		a := &NamedSchedule{session: p.SessionID, caller: caller, ID: wire.NewUUID(), Revision: wire.NewUUID(), token: wire.NewUUID()}
		if action == "create" {
			if len(list) >= 32 {
				return nil, errf("invalid", "this agent already has 32 schedules")
			}
			if err := strictJSON(p.Spec, &a.Spec); err != nil {
				return nil, err
			}
		} else {
			a.ID, a.caller = old.ID, old.caller // Editing never silently grants execution under a new principal.
			a.Spec = old.Spec
			// Decode the patch into the existing definition; absent fields preserve their values.
			if len(p.Patch) == 0 || bytes.Equal(p.Patch, []byte("null")) {
				return nil, errf("invalid", "pass a schedule patch")
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(p.Patch, &fields); err != nil {
				return nil, errf("invalid", "pass a schedule patch")
			}
			for _, v := range fields {
				if bytes.Equal(v, []byte("null")) {
					return nil, errf("invalid", "schedule fields cannot be null; clear text with an empty string")
				}
			}
			if err := strictJSON(p.Patch, &a.Spec); err != nil {
				return nil, err
			}
			c.previous = old.token
		}
		if err := validateNamed(&a.Spec); err != nil {
			return nil, err
		}
		for _, other := range list {
			if other.ID != a.ID && strings.EqualFold(other.Spec.Name, a.Spec.Name) {
				return nil, errf("conflict", "another schedule has that name")
			}
		}
		var previous *time.Time
		if old != nil && a.Spec.Kind == "interval" && old.Spec.Kind == a.Spec.Kind && old.Spec.At == a.Spec.At {
			previous = &now
		}
		at, err := nextNamed(&a.Spec, now, previous)
		if err != nil {
			return nil, err
		}
		if old != nil && !old.Spec.Paused && !a.Spec.Paused && sameCadence(old.Spec, a.Spec) {
			a.NextAt = old.NextAt
			a.token = old.token
		} else if !a.Spec.Paused {
			a.NextAt = &at
		}
		c.next = a
		result = body(a)
	}
	if old != nil && (action == "delete" || c.next.Spec.Paused) {
		if err := s.cancelNamedQueued(ctx, old.ID, &w, "Schedule paused or removed"); err != nil {
			return nil, err
		}
	}
	fields := []string{}
	scheduleID := p.ID
	if action == "create" {
		scheduleID = c.next.ID
	}
	if c.next != nil {
		var before, after map[string]any
		_ = json.Unmarshal(body(c.next.Spec), &after)
		if old != nil {
			_ = json.Unmarshal(body(old.Spec), &before)
		}
		for key, value := range after {
			if before[key] != value {
				fields = append(fields, key)
			}
		}
		for key := range before {
			if _, ok := after[key]; !ok {
				fields = append(fields, key)
			}
		}
		slices.Sort(fields)
	}
	c.command = &scheduleCommand{caller: caller, id: p.RequestID, digest: digest, result: result, scheduleID: scheduleID, action: action, fields: fields, at: now}
	w.Changes = append(w.Changes, touch(sess))
	if _, err := s.commit(ctx, w); err != nil {
		return nil, err
	}
	// The outbox survives an offline relay. Reconciliation retries it independently.
	go s.flushScheduleTimers(context.Background())
	return result, nil
}
func sameCadence(a, b NamedScheduleSpec) bool {
	return a.Kind == b.Kind && a.At == b.At && a.Hours == b.Hours && a.Time == b.Time && a.Zone == b.Zone && a.Day == b.Day
}
func (s *Service) cancelNamedQueued(ctx context.Context, id string, w *Write, reason string) error {
	rows, err := s.store.db.QueryContext(ctx, "SELECT turn_id FROM schedule_runs WHERE schedule_id=? AND status='queued'", id)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		t, err := s.store.Turn(ctx, id)
		if err != nil {
			return err
		}
		if t != nil && t.Status == TurnQueued {
			now := time.Now().UTC()
			t.Status, t.EndedAt = TurnInterrupted, &now
			t.Failure = &Failure{Class: "cancelled", Message: reason}
			w.Changes = append(w.Changes, t)
		}
	}
	return nil
}
func (s *Service) flushScheduleTimers(ctx context.Context) {
	s.scheduleTimerMu.Lock()
	defer s.scheduleTimerMu.Unlock()
	if s.ChangeWake == nil {
		return
	}
	rows, err := s.store.db.QueryContext(ctx, "SELECT token,due_at FROM schedule_timer_outbox")
	if err != nil {
		return
	}
	type timer struct{ token, stamp string }
	var list []timer
	for rows.Next() {
		var t timer
		if rows.Scan(&t.token, &t.stamp) != nil {
			rows.Close()
			return
		}
		list = append(list, t)
	}
	if errors.Join(rows.Err(), rows.Close()) != nil {
		return
	}
	for _, t := range list {
		var at *time.Time
		if t.stamp != "" {
			v, err := time.Parse(time.RFC3339Nano, t.stamp)
			if err != nil {
				continue
			}
			at = &v
		}
		if s.ChangeWake(ctx, t.token, at) == nil {
			_, _ = s.store.db.ExecContext(ctx, "DELETE FROM schedule_timer_outbox WHERE token=? AND due_at=?", t.token, t.stamp)
		}
	}
}

// deliverNamedSchedule consumes a token only with its occurrence and turn. Replayed timers
// cannot append a second input, including a crash immediately after the transaction commits.
func (s *Service) deliverNamedSchedule(ctx context.Context, token string) (bool, error) {
	a, err := scanNamedSchedule(s.store.db.QueryRowContext(ctx, "SELECT id,session_id,token,caller,definition,due_at,revision FROM named_schedules WHERE token=?", token))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if a.NextAt == nil {
		return true, errors.New("schedule is paused")
	}
	now := time.Now().UTC()
	if err := notDue("schedule", *a.NextAt, now); err != nil {
		return true, err
	}
	if err := validateNamed(&a.Spec); err != nil {
		return true, err
	}
	l := s.session(a.session)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, a.session)
	if err != nil {
		return true, err
	}
	if sess == nil || sess.Agent == nil {
		return true, errf("not_found", "named agent missing")
	}
	if err := l.load(ctx, s.store, a.session); err != nil {
		return true, err
	}
	due, missed := *a.NextAt, int64(0)
	if a.Spec.Kind == "interval" {
		period := a.Spec.Hours * 3600
		missed = (now.Unix() - due.Unix()) / period
		due = time.Unix(due.Unix()+missed*period, int64(due.Nanosecond())).UTC()
		if due.After(now) {
			missed--
			due = time.Unix(due.Unix()-period, int64(due.Nanosecond())).UTC()
		}
	} else {
		for {
			n, e := nextNamed(&a.Spec, due, &due)
			if e != nil {
				return true, e
			}
			if n.After(now) {
				break
			}
			due = n
			missed++
		}
	}
	at, err := nextNamed(&a.Spec, now, &due)
	if err != nil {
		return true, err
	}
	r := &ScheduleRun{ID: wire.NewUUID(), ScheduleID: a.ID, Name: a.Spec.Name, Spec: a.Spec, DefinitionRevision: a.Revision, RegisteredAt: *a.NextAt, DueAt: due, AdmittedAt: now, Missed: missed, Status: "queued", Revision: wire.NewUUID(), session: a.session, token: token, caller: a.caller}
	a.token, a.NextAt = wire.NewUUID(), &at
	c := &namedScheduleWrite{session: a.session, previous: token, next: a, run: r}
	w := Write{namedSchedule: c}
	queued, err := s.store.TurnsWithStatus(ctx, a.session, TurnQueued)
	if err != nil {
		return true, err
	}
	var already int
	err = s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE schedule_id=? AND status='queued'", a.ID).Scan(&already)
	if err != nil {
		return true, err
	}
	reason := ""
	if sess.PendingRequest != nil {
		reason = "Waiting for a response"
	} else if len(sess.BackgroundTasks) > 0 {
		reason = "Background work is running"
	} else if isActive(sess) || sess.ActiveTurnID != nil {
		reason = "Agent is working"
	} else if len(queued) > 0 {
		reason = "Work is queued"
	} else if sess.Status == StatusFailed {
		reason = "Previous execution needs review"
	}
	allowed, known := s.scheduleAuthority(a.caller)
	if !known {
		return true, errf("unavailable", "waiting for the current schedule permission directory")
	}
	if !allowed {
		r.Status, r.Reason = "cancelled", "Permission revoked"
		a.Spec.Paused = true
		a.Revision = wire.NewUUID()
		a.NextAt = nil
	} else if already > 0 {
		r.Status, r.Reason = "skipped", "Already queued"
	} else if a.Spec.WhenDue == "skip" && reason != "" {
		r.Status, r.Reason = "skipped", reason
	}
	var after []func()
	var compactMessage string
	if r.Status == "queued" {
		text := fmt.Sprintf("Scheduled assignment from Outpost: %s\nIntended occurrence: %s\nAdmitted: %s\n", a.Spec.Name, ts(due), ts(now))
		if strings.TrimSpace(a.Spec.Task) == "" {
			text += "\nCarry out your standing job using the instructions in your agent definition."
		} else {
			text += "\n" + a.Spec.Task
		}
		// A task is text an agent may have set: it cannot carry the machine's answer block.
		text = GuardAnswerTag(text)
		messageID := newID("itm")
		if a.Spec.CompactAfter {
			compactMessage = messageID
		}
		if reason != "" {
			l.turnOrd++
			l.itemOrd++
			t := &Turn{ID: newID("trn"), SessionID: a.session, Ordinal: l.turnOrd, Status: TurnQueued, Trigger: "scheduled", StartedAt: now}
			r.TurnID = t.ID
			w.Changes = append(w.Changes, t, &Item{ID: messageID, SessionID: a.session, TurnID: t.ID, Ordinal: l.itemOrd, Type: "user_message", Status: ItemCompleted, StartedAt: now, EndedAt: &now, Body: body(map[string]any{"text": text, "images": []string{}, "intent": "queued"})}, touch(sess))
		} else {
			after, err = s.planSend(ctx, l, sess, &w, TurnInput{MessageID: messageID, Text: text, Scheduled: true}, "queue")
			if err != nil {
				l.loaded = false
				return true, err
			}
			for _, change := range w.Changes {
				if t, ok := change.(*Turn); ok {
					r.TurnID = t.ID
				}
			}
		}
	} else {
		r.EndedAt = &now
		w.Changes = append(w.Changes, touch(sess))
	}
	if _, err = s.commit(ctx, w); err != nil {
		l.loaded = false
		return true, err
	}
	if compactMessage != "" {
		s.markCompactAfter(a.session, compactMessage)
	}
	for _, f := range after {
		l.effects.push(f)
	}
	go s.flushScheduleTimers(context.Background())
	return true, nil
}

// keepRunTurn updates history atomically with the turn lifecycle, including recovery.
func keepRunTurn(ctx context.Context, tx *sql.Tx, t *Turn) error {
	var data []byte
	err := tx.QueryRowContext(ctx, "SELECT payload FROM schedule_runs WHERE turn_id=?", t.ID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var r ScheduleRun
	if err = json.Unmarshal(data, &r); err != nil {
		return err
	}
	switch t.Status {
	case TurnQueued:
		r.Status = "queued"
	case TurnStarting, TurnRunning:
		r.Status = "running"
		r.StartedAt = &t.StartedAt
	default:
		r.Status = t.Status
		r.EndedAt = t.EndedAt
	}
	if t.Failure != nil {
		r.Reason = t.Failure.Message
		if t.Failure.Class == "cancelled" {
			r.Status = "cancelled"
		}
		if t.Failure.Class == "outcome_unknown" {
			r.Status = "outcome_unknown"
		}
	}
	r.Revision = wire.NewUUID()
	_, err = tx.ExecContext(ctx, "UPDATE schedule_runs SET status=?,payload=? WHERE id=?", r.Status, string(body(r)), r.ID)
	return err
}
func (s *Service) namedQueuedAllowed(ctx context.Context, sess *Session, t *Turn, w *Write) (named, allowed bool, err error) {
	var data []byte
	err = s.store.db.QueryRowContext(ctx, "SELECT payload FROM schedule_runs WHERE turn_id=?", t.ID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, true, nil
	}
	if err != nil {
		return true, false, err
	}
	var r ScheduleRun
	if err = json.Unmarshal(data, &r); err != nil {
		return true, false, err
	}
	a, err := scanNamedSchedule(s.store.db.QueryRowContext(ctx, "SELECT id,session_id,token,caller,definition,due_at,revision FROM named_schedules WHERE id=?", r.ScheduleID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return true, false, err
	}
	allowed, known := true, true
	if a != nil {
		allowed, known = s.scheduleAuthority(a.caller)
	}
	if !known {
		return true, false, nil
	}
	if a == nil || a.Spec.Paused || !allowed {
		now := time.Now().UTC()
		t.Status, t.EndedAt = TurnInterrupted, &now
		t.Failure = &Failure{Class: "cancelled", Message: "Schedule disabled or permission revoked"}
		w.Changes = append(w.Changes, t)
		return true, false, nil
	}
	pending, err := s.pendingAfter(ctx, sess.ID, w)
	if err != nil {
		return true, false, err
	}
	return true, len(pending) == 0 && len(sess.BackgroundTasks) == 0, nil
}

type scheduleQuery struct {
	SessionID  string `json:"sessionId"`
	ScheduleID string `json:"scheduleId,omitempty"`
	ID         string `json:"id,omitempty"`
	Before     int64  `json:"before,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Revision   string `json:"revision,omitempty"`
}

func (s *Service) scheduleRuns(ctx context.Context, p scheduleQuery) (any, error) {
	limit := p.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, errf("invalid", "limit must be 1–100")
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT rowid,payload FROM schedule_runs WHERE session_id=? AND (?='' OR schedule_id=?) AND (?='' OR id=?) AND (?=0 OR rowid<?) ORDER BY rowid DESC LIMIT ?`, p.SessionID, p.ScheduleID, p.ScheduleID, p.ID, p.ID, p.Before, p.Before, limit+1)
	if err != nil {
		return nil, err
	}
	out := []ScheduleRun{}
	var cursor int64
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		if len(out) == limit {
			break
		}
		var r ScheduleRun
		if err = json.Unmarshal(raw, &r); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
		cursor = id
	}
	more := len(out) == limit
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if !more {
		cursor = 0
	}
	return map[string]any{"runs": out, "before": cursor}, nil
}
func (s *Service) registerNamedSchedules(router *rpc.Router) {
	for _, action := range []string{"create", "update", "delete"} {
		router.Handle("agents."+action+"Schedule", rpc.Typed(func(c *rpc.Call, p *scheduleMutation) (any, error) {
			if !c.Caller.Has(ScopeSteer) {
				return nil, wire.Errorf(403, "schedules need steer access")
			}
			caller, ok := c.Caller.Stored()
			if !ok {
				return nil, wire.Errorf(403, "a schedule needs an attributed caller")
			}
			result, err := s.mutateSchedule(c.Ctx, action, *p, caller)
			return result, WireError(err)
		}), false)
	}
	router.Handle("agents.listSchedules", rpc.Typed(func(c *rpc.Call, p *wire.SessionIDParams) (any, error) {
		if !c.Caller.Has(ScopeSteer) {
			return nil, wire.Errorf(403, "schedules need steer access")
		}
		sess, err := s.wakeTarget(c.Ctx, p.SessionID, c.Caller)
		if err != nil {
			return nil, WireError(err)
		}
		if sess.Agent == nil {
			return nil, wire.Errorf(404, "choose a named agent")
		}
		list, err := s.store.namedSchedules(c.Ctx, p.SessionID)
		return map[string]any{"schedules": list}, WireError(err)
	}), false)
	router.Handle("agents.listWakes", rpc.Typed(func(c *rpc.Call, p *wire.SessionIDParams) (any, error) {
		if !c.Caller.Has(ScopeSteer) {
			return nil, wire.Errorf(403, "wakes need steer access")
		}
		if _, err := s.wakeTarget(c.Ctx, p.SessionID, c.Caller); err != nil {
			return nil, WireError(err)
		}
		wakes, err := s.store.wakes(c.Ctx, p.SessionID)
		return map[string]any{"wakes": wakes}, WireError(err)
	}), false)
	for _, method := range []string{"agents.listScheduleRuns", "agents.getScheduleRun", "agents.cancelScheduleRun"} {
		router.Handle(method, rpc.Typed(func(c *rpc.Call, p *scheduleQuery) (any, error) {
			if !c.Caller.Has(ScopeSteer) {
				return nil, wire.Errorf(403, "schedule history needs steer access")
			}
			sess, err := s.wakeTarget(c.Ctx, p.SessionID, c.Caller)
			if err != nil {
				return nil, WireError(err)
			}
			if sess.Agent == nil {
				return nil, wire.Errorf(404, "choose a named agent")
			}
			if method != "agents.listScheduleRuns" && p.ID == "" {
				return nil, wire.Errorf(wire.CodeBadParams, "pass a run id")
			}
			if method == "agents.cancelScheduleRun" {
				l := s.session(p.SessionID)
				l.mu.Lock()
				defer l.mu.Unlock()
				var data []byte
				if err := s.store.db.QueryRowContext(c.Ctx, "SELECT payload FROM schedule_runs WHERE session_id=? AND id=?", p.SessionID, p.ID).Scan(&data); err != nil {
					return nil, wire.Errorf(404, "run not found")
				}
				var run ScheduleRun
				if err := json.Unmarshal(data, &run); err != nil {
					return nil, err
				}
				if run.Status != "queued" || p.Revision == "" || p.Revision != run.Revision {
					return nil, wire.Errorf(409, "run changed or already started; reload history")
				}
				t, err := s.store.Turn(c.Ctx, run.TurnID)
				if err != nil {
					return nil, err
				}
				if t == nil || t.Status != TurnQueued {
					return nil, wire.Errorf(409, "run already started")
				}
				now := time.Now().UTC()
				t.Status, t.EndedAt = TurnInterrupted, &now
				t.Failure = &Failure{Class: "cancelled", Message: "Cancelled by user"}
				_, err = s.commit(c.Ctx, Write{Changes: []any{t}})
				if err != nil {
					return nil, WireError(err)
				}
			}
			result, err := s.scheduleRuns(c.Ctx, *p)
			return result, WireError(err)
		}), false)
	}
}

func removeRunTurn(ctx context.Context, tx *sql.Tx, id string) error {
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT payload FROM turns WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var turn Turn
	if err = json.Unmarshal(raw, &turn); err != nil {
		return err
	}
	now := time.Now().UTC()
	turn.Status, turn.EndedAt = TurnInterrupted, &now
	turn.Failure = &Failure{Class: "cancelled", Message: "Queued message removed"}
	return keepRunTurn(ctx, tx, &turn)
}

func (s *Store) pruneScheduleRuns(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM schedule_runs WHERE status IN ('completed','skipped','cancelled','failed','interrupted') AND
 (json_extract(payload,'$.endedAt') < ? OR id NOT IN (
   SELECT id FROM schedule_runs AS kept WHERE kept.schedule_id=schedule_runs.schedule_id AND kept.status NOT IN ('failed','interrupted') ORDER BY rowid DESC LIMIT 900
 )) AND id NOT IN (
   SELECT id FROM schedule_runs AS failures WHERE failures.schedule_id=schedule_runs.schedule_id AND failures.status IN ('failed','interrupted') ORDER BY rowid DESC LIMIT 100
 )`, ts(now.Add(-90*24*time.Hour)))
	return err
}

// scheduleAuthority distinguishes a disconnected directory from a definite revocation.
func (s *Service) scheduleAuthority(caller string) (allowed, known bool) {
	if caller == "" {
		return true, true
	}
	if s.ScheduleAuthority != nil {
		return s.ScheduleAuthority(caller)
	}
	if s.CanWake == nil {
		return false, false
	}
	return s.CanWake(caller), true
}

// reconcileScheduleAuthority cancels unstarted work and asks an active runtime to stop.
// This is best effort for an already in-flight external action; Phase 1 has no effect gateway.
func (s *Service) reconcileScheduleAuthority(ctx context.Context) error {
	rows, err := s.store.db.QueryContext(ctx, "SELECT session_id,turn_id,caller FROM schedule_runs WHERE status IN ('queued','running','waiting')")
	if err != nil {
		return err
	}
	type candidate struct{ session, turn, caller string }
	var list []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.session, &c.turn, &c.caller); err != nil {
			rows.Close()
			return err
		}
		list = append(list, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, c := range list {
		allowed, known := s.scheduleAuthority(c.caller)
		if !known {
			continue
		}
		if allowed {
			if err := s.resumeAllowedSchedule(ctx, c.session); err != nil {
				return err
			}
			continue
		}
		if err := s.stopRevokedSchedule(ctx, c.session, c.turn); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) stopRevokedSchedule(ctx context.Context, sessionID, turnID string) error {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	t, err := s.store.Turn(ctx, turnID)
	if err != nil || t == nil {
		return err
	}
	now := time.Now().UTC()
	w := Write{}
	if t.Status == TurnQueued {
		t.Status, t.EndedAt = TurnInterrupted, &now
		t.Failure = &Failure{Class: "cancelled", Message: "Permission revoked"}
		w.Changes = append(w.Changes, t)
	} else {
		sess, err := s.store.Session(ctx, sessionID)
		if err != nil {
			return err
		}
		if sess == nil || sess.ActiveTurnID == nil || *sess.ActiveTurnID != turnID || l.rt == nil {
			return nil
		}
		var raw []byte
		if err := s.store.db.QueryRowContext(ctx, "SELECT payload FROM schedule_runs WHERE turn_id=?", turnID).Scan(&raw); err != nil {
			return err
		}
		var r ScheduleRun
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.Reason == "Permission revoked; stop requested" {
			return nil
		}
		r.Reason, r.Revision = "Permission revoked; stop requested", wire.NewUUID()
		w.namedSchedule = &namedScheduleWrite{updateRun: &r}
		rt := l.rt
		after := s.effect(&w, sessionID, "turn.interrupt", func() error { return rt.Interrupt() })
		w.Changes = append(w.Changes, touch(sess))
		if _, err := s.commit(ctx, w); err != nil {
			return err
		}
		l.effects.push(after)
		return nil
	}
	_, err = s.commit(ctx, w)
	return err
}

func keepRunSession(ctx context.Context, tx *sql.Tx, sess *Session) error {
	if sess.ActiveTurnID == nil {
		return nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT payload FROM schedule_runs WHERE turn_id=? AND status IN ('running','waiting')", *sess.ActiveTurnID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var r ScheduleRun
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	status := "running"
	if sess.PendingRequest != nil {
		status = "waiting"
	}
	if r.Status == status {
		return nil
	}
	r.Status, r.Revision = status, wire.NewUUID()
	_, err = tx.ExecContext(ctx, "UPDATE schedule_runs SET status=?,payload=? WHERE id=?", r.Status, string(body(r)), r.ID)
	return err
}

func (s *Service) resumeAllowedSchedule(ctx context.Context, id string) error {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil || sess == nil {
		return err
	}
	w := Write{}
	f, err := s.startQueuedOrdinaryWake(ctx, sess, &w)
	if err != nil {
		return err
	}
	if len(w.Changes) == 0 {
		return nil
	}
	if _, err := s.commit(ctx, w); err != nil {
		return err
	}
	if f != nil {
		l.effects.push(f)
	}
	return nil
}

// StartScheduleTimers starts reconciliation after the host has installed its relay and grant callbacks.
// Configure callbacks before calling this method or accepting client mutations.
func (s *Service) StartScheduleTimers() {
	s.scheduleTimersOnce.Do(func() {
		go func() {
			for !s.closing.Load() {
				s.flushScheduleTimers(context.Background())
				_ = s.reconcileScheduleAuthority(context.Background())
				time.Sleep(15 * time.Second)
			}
		}()
	})
}
