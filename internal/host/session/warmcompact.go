package session

import (
	"context"
	"os"
	"strconv"
	"time"
)

// Warm compaction: after a run started by a schedule marked CompactAfter, a named agent's
// conversation is compacted while the prompt cache is still warm, so the next run, past the
// cache's lifetime, starts from a short summary rather than writing the whole history back into
// the cache. It is the person's choice per schedule, under the account's warm_compaction switch.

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
	// cacheLifetime is how long the prompt cache is assumed to stay warm. The longest lifetime is
	// the safe guess: a next run inside it is left alone.
	cacheLifetime = time.Duration(envInt("OUTPOST_WARM_COMPACT_TTL_MINUTES", 60)) * time.Minute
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
	s.compactAfter[sessionID] = messageID
}

// compactTurnEnded is called, as an effect after the commit, when a turn of sessionID ends;
// ordinal is the session's last turn ordinal then. If that
// turn was a marked scheduled run that completed, the check is armed for after the settle time.
// started says the end of the turn started a queued one, so the conversation has moved on.
func (s *Service) compactTurnEnded(ctx context.Context, sessionID, turnID, status string, ordinal int, started bool) {
	s.compactMu.Lock()
	messageID, ok := s.compactAfter[sessionID]
	if ok {
		delete(s.compactAfter, sessionID)
	}
	s.compactMu.Unlock()
	if !ok {
		return
	}
	if item, err := s.store.Item(ctx, messageID); err != nil || item == nil || item.TurnID != turnID {
		if err == nil && item != nil && item.TurnID != turnID {
			s.markCompactAfter(sessionID, messageID) // a turn ahead of the run ended; keep waiting
		}
		return
	}
	if status != TurnCompleted || started {
		return
	}
	time.AfterFunc(compactSettle, func() {
		if err := s.compactIfWarm(context.Background(), sessionID, ordinal); err != nil {
			s.Logf("session %s: warm compaction: %v", sessionID, err)
		}
	})
}

// compactDecision is everything compactIfWarm decides on, read under the session lock.
type compactDecision struct {
	enabled, capable, named, idle, sameTurn, scheduleOn bool
	nextRun                                             *time.Time
	used                                                int64
	now                                                 time.Time
}

// compactReason says why a compaction is skipped, or "" to go ahead.
func (d compactDecision) skip() string {
	switch {
	case !d.enabled:
		return "the warm_compaction switch is off"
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
	case d.nextRun == nil:
		return "no next run is known"
	case d.nextRun.Sub(d.now) <= cacheLifetime:
		return "the next run is inside the cache lifetime"
	case d.used < compactMin:
		return "the conversation is small"
	}
	return ""
}

// compactIfWarm checks again, after the settle time, that the run's conversation should be
// compacted, and queues the harness's compact command if so.
func (s *Service) compactIfWarm(ctx context.Context, sessionID string, ordinal int) error {
	if s.closing.Load() {
		return nil
	}
	d := compactDecision{now: time.Now(), enabled: s.WarmCompaction != nil && s.WarmCompaction()}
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
		if row != nil && row.Schedule != nil {
			d.scheduleOn = row.Schedule.CompactAfter
			d.nextRun = row.NextAt
		}
		wakes, err := s.store.wakes(ctx, sessionID)
		if err != nil {
			return false, err
		}
		for _, w := range wakes {
			if d.nextRun == nil || w.At.Before(*d.nextRun) {
				at := w.At
				d.nextRun = &at
			}
		}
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
