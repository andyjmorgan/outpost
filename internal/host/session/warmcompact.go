package session

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"time"
)

// Warm compaction: after a run started by a schedule marked CompactAfter, a named agent's
// conversation is compacted while the prompt cache is still warm (reading it costs a tenth of
// writing it), so the next run starts from a short summary: it neither writes the whole history
// back into an expired cache nor reads it again on every call. It is the person's choice per
// schedule; the next run's timing does not matter.

// compactInstructions follow the harness's compact command.
const compactInstructions = "Keep, nearly word for word, the latest scheduled assignment and the report you gave for it. " +
	"Keep open commitments and questions to the person, the IDs, watermarks and links named in the last two runs, " +
	"and every instruction from the person that still applies. Drop tool output and anything already settled. " +
	"Anything that must survive every compaction belongs in a file, not only in this conversation."

var (
	// compactSettle is how long after the run the host waits, so a reply to the run's report
	// keeps the conversation as it is. Well inside the shortest cache lifetime.
	compactSettle = time.Minute
	// compactMin is the context size below which compacting costs more than it saves.
	compactMin = envInt("OUTPOST_WARM_COMPACT_MIN", 100_000)
)

func envInt(name string, def int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(name), 10, 64); err == nil && n > 0 {
		return n
	}
	return def
}

// markCompactAfter notes that the scheduled turn carrying message should be followed by a
// compaction. The note is kept in memory only: after a restart the run is simply not compacted.
func (s *Service) markCompactAfter(sessionID, messageID string) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.compactAfter == nil {
		s.compactAfter = map[string]string{}
	}
	s.compactAfter[messageID] = sessionID
}

// compactTurnEnded is called, as an effect after the commit, when a turn of sessionID ends;
// ordinal is the session's last turn ordinal then. If that
// turn was a marked scheduled run that completed, the check is armed for after the settle time.
// started says the end of the turn started a queued one, so the conversation has moved on.
func (s *Service) compactTurnEnded(ctx context.Context, sessionID, turnID, status string, ordinal int, started bool) {
	s.compactMu.Lock()
	var messages []string
	for message, id := range s.compactAfter {
		if id == sessionID {
			messages = append(messages, message)
		}
	}
	s.compactMu.Unlock()
	found := false
	for _, messageID := range messages {
		item, err := s.store.Item(ctx, messageID)
		if err != nil || item == nil || item.TurnID != turnID {
			continue
		}
		s.compactMu.Lock()
		delete(s.compactAfter, messageID)
		s.compactMu.Unlock()
		found = true
	}
	if !found {
		return
	}
	var scheduleID string
	_ = s.store.db.QueryRowContext(ctx, "SELECT schedule_id FROM schedule_runs WHERE turn_id=?", turnID).Scan(&scheduleID)
	if status != TurnCompleted || started {
		return
	}
	time.AfterFunc(compactSettle, func() {
		if err := s.compactIfWarm(context.Background(), sessionID, ordinal, scheduleID); err != nil {
			s.Logf("session %s: warm compaction: %v", sessionID, err)
		}
	})
}

// compactDecision is everything compactIfWarm decides on, read under the session lock.
type compactDecision struct {
	capable, named, idle, sameTurn, scheduleOn bool
	used                                       int64
}

// compactReason says why a compaction is skipped, or "" to go ahead.
func (d compactDecision) skip() string {
	switch {
	case !d.named:
		return "not a named agent"
	case !d.capable:
		return "the harness cannot compact on request"
	case !d.scheduleOn:
		return "the schedule no longer asks for it"
	case !d.idle:
		return "the session is busy or waiting on the person"
	case !d.sameTurn:
		return "the conversation moved on"
	case d.used < compactMin:
		return "the conversation is small"
	}
	return ""
}

// compactIfWarm checks again, after the settle time, that the run's conversation should be
// compacted, and queues the harness's compact command if so.
func (s *Service) compactIfWarm(ctx context.Context, sessionID string, ordinal int, scheduleIDs ...string) error {
	if s.closing.Load() {
		return nil
	}
	d := compactDecision{}
	command := ""
	read := func() (bool, error) {
		l := s.session(sessionID)
		l.mu.Lock()
		defer l.mu.Unlock()
		sess, err := s.store.Session(ctx, sessionID)
		if err != nil || sess == nil {
			return false, err
		}
		if err := l.load(ctx, s.store, sessionID); err != nil {
			return false, err
		}
		d.named = sess.Agent != nil
		if a := s.adapter(sess.Harness, sess.Profile); a != nil {
			command = a.Capabilities().Compact
		}
		d.capable = command != ""
		d.idle = sess.Status == StatusIdle && sess.ActiveTurnID == nil && sess.PendingRequest == nil &&
			len(sess.BackgroundTasks) == 0 && sess.ArchivedAt == nil && l.rt != nil
		d.sameTurn = l.turnOrd == ordinal
		row, err := s.store.loadSchedule(ctx, scheduleBySession, sessionID)
		if err != nil {
			return false, err
		}
		d.scheduleOn = row != nil && row.Schedule != nil && row.Schedule.CompactAfter
		if len(scheduleIDs) > 0 && scheduleIDs[0] != "" {
			a, err := scanNamedSchedule(s.store.db.QueryRowContext(ctx, "SELECT id,session_id,token,caller,definition,due_at,revision FROM named_schedules WHERE id=? AND session_id=?", scheduleIDs[0], sessionID))
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			d.scheduleOn = a != nil && !a.Spec.Paused && a.Spec.CompactAfter
		}
		queued, err := s.store.TurnsWithStatus(ctx, sessionID, TurnQueued)
		if err != nil {
			return false, err
		}
		d.idle = d.idle && len(queued) == 0

		return true, nil
	}
	if ok, err := read(); err != nil || !ok {
		return err
	}
	d.used = compactMin // not read yet: let the other rules speak first
	if reason := d.skip(); reason != "" {
		s.Logf("session %s: warm compaction skipped: %s", sessionID, reason)
		return nil
	}
	// Asking the running harness for its context sends nothing to the model.
	details, err := s.InspectIf(ctx, sessionID, true)
	if err != nil {
		return err
	}
	d.used = 0
	if details.Context != nil {
		d.used = details.Context.Used
	}
	if reason := d.skip(); reason != "" {
		s.Logf("session %s: warm compaction skipped: %s", sessionID, reason)
		return nil
	}
	// The conversation may have moved on while the harness was asked.
	if ok, err := read(); err != nil || !ok {
		return err
	}
	if reason := d.skip(); reason != "" {
		s.Logf("session %s: warm compaction skipped: %s", sessionID, reason)
		return nil
	}
	s.Logf("session %s: compacting %d tokens while the cache is warm", sessionID, d.used)
	return s.queueScheduled(ctx, sessionID, command+" "+compactInstructions, Write{})
}
