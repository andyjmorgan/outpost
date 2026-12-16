package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// AgentSchedule is a named agent's recurring assignment, as the store keeps it. One-off runs are
// wakes (wake.go).
type AgentSchedule struct {
	Kind  string `json:"kind"`
	At    string `json:"at,omitempty"`
	Hours int64  `json:"hours,omitempty"`
	Time  string `json:"time,omitempty"`
	Zone  string `json:"zone,omitempty"`
	Task  string `json:"task,omitempty"`
	// Paused keeps the schedule without running it: no next run, and no timer at the control
	// plane, so a paused schedule leaves nothing there.
	Paused bool `json:"paused,omitempty"`
	// CompactAfter asks for the conversation to be compacted after a run this schedule started,
	// while the prompt cache is still warm (warmcompact.go).
	CompactAfter bool `json:"compactAfter,omitempty"`
}

// PauseScheduleCapability says this host keeps a paused schedule (AgentSchedule.Paused). A host
// without it drops the field, so a client must not offer pause to one.
const PauseScheduleCapability = "agents.pauseSchedule"

// CompactAfterCapability says this host keeps AgentSchedule.CompactAfter. A host without it drops
// the field, so a client must not offer the setting to one.
const CompactAfterCapability = "agents.compactAfter"

// ScheduleState is a named agent's schedule and its pending wakes. Only the opaque tokens and
// their times go to the control plane.
type ScheduleState struct {
	Schedule *AgentSchedule `json:"schedule"`
	NextAt   *time.Time     `json:"nextAt,omitempty"`
	Revision string         `json:"revision"`
	Wakes    []Wake         `json:"wakes"`
}

type scheduleRow struct {
	ScheduleState
	session, token, caller string
}

func nextOccurrence(a *AgentSchedule, after time.Time, previous *time.Time) (time.Time, error) {
	switch a.Kind {
	case "interval":
		anchor, err := time.Parse(time.RFC3339Nano, a.At)
		if err != nil || a.Time != "" || a.Zone != "" {
			return time.Time{}, errf("invalid", "choose an RFC3339 first run for the interval")
		}
		// Hours and the next deadline must fit on the RFC3339 wire.
		last := time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
		if a.Hours < 1 || a.Hours > (last.Unix()-anchor.Unix())/3600 {
			return time.Time{}, errf("invalid", "choose a positive whole number of hours within the supported date range")
		}
		if anchor.After(after) {
			return anchor.UTC(), nil
		}
		if previous == nil {
			return time.Time{}, errf("invalid", "choose a first run in the future")
		}
		// Keep the first run's phase, even after downtime or a change of clocks.
		period := a.Hours * 3600
		slot := after.Unix() - (after.Unix()-anchor.Unix())%period
		next := time.Unix(slot, int64(anchor.Nanosecond())).UTC()
		if !next.After(after) {
			next = time.Unix(slot+period, int64(anchor.Nanosecond())).UTC()
		}
		if next.After(last) {
			return time.Time{}, errf("invalid", "the next run exceeds the supported date range")
		}
		return next, nil
	case "daily":
		clock, err := time.Parse("15:04", a.Time)
		if err != nil || clock.Format("15:04") != a.Time || a.At != "" || a.Hours != 0 {
			return time.Time{}, errf("invalid", "choose a daily time in HH:MM format")
		}
		loc, err := time.LoadLocation(a.Zone)
		if a.Zone == "" || a.Zone == "Local" || err != nil {
			return time.Time{}, errf("invalid", "choose an IANA time zone")
		}
		// Walking actual minutes skips nonexistent wall times. On a clock rollback,
		// never run the same local date twice, even if its scheduled hour repeats.
		lastDate := ""
		if previous != nil {
			lastDate = previous.In(loc).Format(time.DateOnly)
		}
		start := after.UTC().Truncate(time.Minute).Add(time.Minute)
		for t := start; t.Before(start.Add(72 * time.Hour)); t = t.Add(time.Minute) {
			local := t.In(loc)
			if local.Hour() == clock.Hour() && local.Minute() == clock.Minute() && local.Format(time.DateOnly) != lastDate {
				return t, nil
			}
		}
		return time.Time{}, errf("invalid", "no next occurrence in this time zone")
	default:
		return time.Time{}, errf("invalid", "choose daily or interval; a one-off run is a wake")
	}
}

const (
	selectSchedule    = "SELECT session_id,token,caller,definition,due_at,revision FROM agent_schedules WHERE "
	scheduleBySession = selectSchedule + "session_id=?"
	scheduleByToken   = selectSchedule + "token=?"
)

func (s *Store) loadSchedule(ctx context.Context, query, value string) (*scheduleRow, error) {
	var r scheduleRow
	var definition []byte
	var stamp string
	err := s.db.QueryRowContext(ctx, query, value).Scan(&r.session, &r.token, &r.caller, &definition, &stamp, &r.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(definition, &r.Schedule); err != nil {
		return nil, err
	}
	if stamp == "" { // paused
		return &r, nil
	}
	due, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return nil, err
	}
	r.NextAt = &due
	return &r, nil
}

// dueStamp is the stored next run: empty for a paused schedule, which has none.
func (r *scheduleRow) dueStamp() string {
	if r.NextAt == nil {
		return ""
	}
	return ts(*r.NextAt)
}

// The token comparison also guards against a replay after another process has
// replaced the occurrence. Settlement shares the transaction that queues the turn.
type scheduleChange struct {
	id, previous string
	next         *scheduleRow
}

func (c scheduleChange) apply(ctx context.Context, tx *sql.Tx) error {
	var res sql.Result
	var err error
	switch {
	case c.next == nil:
		res, err = tx.ExecContext(ctx, "DELETE FROM agent_schedules WHERE session_id=? AND token=?", c.id, c.previous)
	case c.previous == "":
		r := c.next
		res, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO agent_schedules(session_id,token,caller,definition,due_at,revision) VALUES(?,?,?,?,?,?)", c.id, r.token, r.caller, string(body(r.Schedule)), r.dueStamp(), r.Revision)
	default:
		r := c.next
		res, err = tx.ExecContext(ctx, "UPDATE agent_schedules SET token=?,caller=?,definition=?,due_at=?,revision=? WHERE session_id=? AND token=?", r.token, r.caller, string(body(r.Schedule)), r.dueStamp(), r.Revision, c.id, c.previous)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errf("conflict", "the schedule changed; reopen it and try again")
	}
	return err
}

// scheduleEdit is what agents.setSchedule asks for.
type scheduleEdit struct {
	Schedule *AgentSchedule
	Cancel   bool
	Revision *string
}

func (s *Service) schedule(ctx context.Context, id string, edit *scheduleEdit, caller string) (ScheduleState, error) {
	return s.scheduleFor(ctx, id, edit, caller, rpc.Caller{})
}

func (s *Service) scheduleFor(ctx context.Context, id string, edit *scheduleEdit, callerStr string, caller rpc.Caller) (ScheduleState, error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	var state ScheduleState
	migrated, err := s.store.usesNamedSchedules(ctx, id)
	if err != nil {
		return state, err
	}
	if migrated {
		if edit != nil {
			return state, errf("conflict", "update this client to manage named schedules")
		}
		list, err := s.store.namedSchedules(ctx, id)
		if err != nil {
			return state, err
		}
		if len(list) > 1 || (len(list) == 1 && (list[0].Spec.Kind == "weekly" || list[0].Spec.WhenDue != "wait")) {
			return state, errf("conflict", "update this client to read named schedules")
		}
		if len(list) == 1 {
			a := list[0]
			state.Schedule = &a.Spec.AgentSchedule
			state.NextAt = a.NextAt
			state.Revision = a.Revision
		}
		state.Wakes, err = s.store.wakes(ctx, id)
		return state, err
	}
	l := s.session(id)
	l.mu.Lock()
	if edit == nil {
		sess, err := s.wakeTarget(ctx, id, caller)
		if err != nil {
			l.mu.Unlock()
			return state, err
		}
		if sess.Agent != nil {
			old, err := s.store.loadSchedule(ctx, scheduleBySession, id)
			if err != nil {
				l.mu.Unlock()
				return state, err
			}
			if old != nil {
				state = old.ScheduleState
			}
		}
		state.Wakes, err = s.store.wakes(ctx, id)
		l.mu.Unlock()
		return state, err
	}
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		l.mu.Unlock()
		return state, err
	}
	if sess == nil || sess.Agent == nil {
		l.mu.Unlock()
		return state, errf("not_found", "choose a named agent's permanent session")
	}
	if sess.Agent.PendingTimers {
		l.mu.Unlock()
		return state, errf("conflict", "restore or discard the imported timers before editing this schedule")
	}
	old, err := s.store.loadSchedule(ctx, scheduleBySession, id)
	if err != nil {
		l.mu.Unlock()
		return state, err
	}
	prev := ""
	if old != nil {
		state = old.ScheduleState
		prev = old.token
	}
	if state.Wakes, err = s.store.wakes(ctx, id); err != nil {
		l.mu.Unlock()
		return state, err
	}
	l.mu.Unlock()
	definition := edit.Schedule
	if (definition == nil && old == nil) || (definition != nil && old != nil && *definition == *old.Schedule && callerStr == old.caller) {
		return state, nil
	}
	if edit.Revision != nil && *edit.Revision != state.Revision {
		return state, errf("conflict", "the schedule changed; reopen it and try again")
	}
	change := scheduleChange{id: id, previous: prev}
	if definition != nil {
		if s.ChangeWake == nil {
			return state, errNoScheduler
		}
		if len(definition.Task) > 64<<10 {
			return state, errf("invalid", "assignment exceeds 64 KiB")
		}
		now := time.Now()
		var previous *time.Time
		if old != nil && definition.Kind == "interval" && old.Schedule.Kind == "interval" && old.Schedule.At == definition.At {
			previous = old.NextAt // Editing an existing interval may keep its original first run.
			if previous == nil {
				// Resuming a paused interval: keep its phase, from now on.
				previous = &now
			}
		}
		// A paused schedule is still checked, so it can be resumed as it is.
		at, err := nextOccurrence(definition, now, previous)
		if err != nil {
			return state, err
		}
		next := &scheduleRow{
			session: id, caller: callerStr, token: wire.NewUUID(),
			ScheduleState: ScheduleState{Schedule: definition, NextAt: &at, Revision: wire.NewUUID()},
		}
		if definition.Paused {
			next.NextAt = nil
		} else if err = s.ChangeWake(ctx, next.token, &at); err != nil {
			return state, err
		}
		change.next = next
	}
	if _, err = s.store.Commit(ctx, Write{schedule: &change}); err != nil {
		if change.next != nil && change.next.NextAt != nil {
			s.withdraw(ctx, change.next.token)
		}
		return state, err
	}
	// A paused schedule had no timer to withdraw.
	if prev != "" && old.NextAt != nil {
		s.withdraw(ctx, prev)
	}
	result := ScheduleState{Wakes: state.Wakes}
	if change.next != nil {
		result = change.next.ScheduleState
		result.Wakes = state.Wakes
	}
	return result, nil
}

// Called with wakeMu held. A late delivery produces one catch-up turn and
// advances directly to the next future occurrence.
func (s *Service) deliverSchedule(ctx context.Context, token string) error {
	r, err := s.store.loadSchedule(ctx, scheduleByToken, token)
	if err != nil || r == nil {
		return err
	}
	if r.NextAt == nil {
		return errors.New("schedule is paused")
	}
	now := time.Now()
	if err := notDue("schedule", *r.NextAt, now); err != nil {
		return err
	}
	change := scheduleChange{id: r.session, previous: token}
	if r.caller != "" && (s.CanWake == nil || !s.CanWake(r.caller)) {
		_, err = s.store.Commit(ctx, Write{schedule: &change})
		return err
	}
	if s.ChangeWake == nil {
		return errNoScheduler
	}
	at, err := nextOccurrence(r.Schedule, now, r.NextAt)
	if err != nil {
		return err
	}
	r.token, r.NextAt = wire.NewUUID(), &at
	if err = s.ChangeWake(ctx, r.token, &at); err != nil {
		return err
	}
	change.next = r
	text := "Scheduled assignment from Outpost. Carry out your standing job using the instructions in your agent definition."
	if strings.TrimSpace(r.Schedule.Task) != "" {
		text = "Scheduled assignment from Outpost:\n\n" + r.Schedule.Task
	}
	messageID := newID("itm")
	err = s.queueScheduledFor(ctx, r.session, text, Write{schedule: &change}, "", messageID)
	if err != nil {
		s.withdraw(ctx, change.next.token)
		return err
	}
	if r.Schedule.CompactAfter {
		s.markCompactAfter(r.session, messageID)
	}
	return nil
}

func (s *Service) registerSchedules(r *rpc.Router) {
	s.registerNamedSchedules(r)
	r.Handle(wire.MethodAgentsGetSchedule, rpc.Typed(func(c *rpc.Call, p *wire.SessionIDParams) (any, error) {
		if !c.Caller.Has(ScopeSteer) {
			return nil, wire.Errorf(403, `agents.getSchedule needs the "steer" scope`)
		}
		state, err := s.scheduleFor(c.Ctx, p.SessionID, nil, "", c.Caller)
		if err != nil {
			return nil, WireError(err)
		}
		return scheduleWire(state), nil
	}), false)
	r.Handle(wire.MethodAgentsSetSchedule, rpc.Typed(func(c *rpc.Call, p *wire.AgentsSetScheduleParams) (any, error) {
		if !c.Caller.Has(ScopeSteer) {
			return nil, wire.Errorf(403, `agents.setSchedule needs the "steer" scope`)
		}
		sess, err := s.store.Session(c.Ctx, p.SessionID)
		if err != nil {
			return nil, WireError(err)
		}
		if sess == nil || sess.Agent == nil {
			return nil, wire.Errorf(404, "choose a named agent")
		}
		if p.Revision == nil {
			return nil, wire.Errorf(wire.CodeConflict, "read the schedule and pass its revision before editing")
		}
		if p.Schedule != nil && p.Schedule.Paused == nil {
			old, err := s.store.loadSchedule(c.Ctx, scheduleBySession, p.SessionID)
			if err != nil {
				return nil, WireError(err)
			}
			if old != nil && old.Schedule.Paused {
				return nil, wire.Errorf(wire.CodeConflict, "update this client to preserve the paused schedule")
			}
		}
		edit := scheduleEdit{Schedule: scheduleFromWire(p.Schedule), Cancel: wire.Val(p.Cancel, false), Revision: p.Revision}
		if (edit.Schedule == nil) != edit.Cancel {
			return nil, wire.Errorf(wire.CodeBadParams, "pass a schedule or cancel")
		}
		caller, ok := c.Caller.Stored()
		if !ok {
			return nil, wire.Errorf(403, "a schedule needs the Outpost MCP key")
		}
		state, err := s.scheduleFor(c.Ctx, p.SessionID, &edit, caller, c.Caller)
		if err != nil {
			return nil, WireError(err)
		}
		return scheduleWire(state), nil
	}), false)
}

// scheduleFromWire is a schedule as a client sent it.
func scheduleFromWire(in *wire.AgentScheduleSpec) *AgentSchedule {
	if in == nil {
		return nil
	}
	return &AgentSchedule{Kind: in.Kind, At: wire.Val(in.At, ""), Hours: wire.Val(in.Hours, 0), Time: wire.Val(in.Time, ""), Zone: wire.Val(in.Zone, ""), Task: wire.Val(in.Task, ""), Paused: wire.Val(in.Paused, false), CompactAfter: wire.Val(in.CompactAfter, false)}
}

// scheduleWire is a schedule's state as the contract sends it.
func scheduleWire(st ScheduleState) wire.AgentScheduleState {
	out := wire.AgentScheduleState{NextAt: wire.TimePtr(st.NextAt), Revision: st.Revision, Wakes: []wire.AgentWake{}}
	for _, w := range st.Wakes {
		out.Wakes = append(out.Wakes, wire.AgentWake{ID: w.ID, At: wire.Time(w.At), Message: wire.Opt(w.Message)})
	}
	if a := st.Schedule; a != nil {
		out.Schedule = &wire.AgentScheduleSpec{Kind: a.Kind, At: wire.Opt(a.At), Hours: wire.Opt(a.Hours), Time: wire.Opt(a.Time), Zone: wire.Opt(a.Zone), Task: wire.Opt(a.Task), Paused: wire.Opt(a.Paused), CompactAfter: wire.Opt(a.CompactAfter)}
	}
	return out
}
