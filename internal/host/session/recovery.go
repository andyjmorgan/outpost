package session

import (
	"context"
	"time"
)

// Recover puts the record straight after the agent was restarted: the harness processes are
// gone, so nothing can still be running. Effects tied to those processes are cancelled and
// never sent again.
func (s *Service) Recover(ctx context.Context) error {
	effects, err := s.store.PendingEffects(ctx)
	if err != nil {
		return err
	}
	unsent := map[string]bool{} // sessions whose prompt was never handed to the harness
	for _, e := range effects {
		if e.Kind == "turn.start" {
			unsent[e.SessionID] = true
		}
		if e.ProcessBound {
			if err := s.store.FinishEffect(ctx, e.ID, "cancelled"); err != nil {
				return err
			}
		}
	}
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		pending, err := s.store.Requests(ctx, sess.ID, true)
		if err != nil {
			return err
		}
		open, err := s.store.OpenItems(ctx, sess.ID)
		if err != nil {
			return err
		}
		// An idle session can still have something open: a sub-agent its process was keeping
		// in the background, which went with the process.
		queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
		if err != nil {
			return err
		}
		if sess.ActiveTurnID == nil && len(pending) == 0 && len(sess.BackgroundTasks) == 0 && !isActive(sess.Status) && len(open) == 0 && len(queued) == 0 {
			continue
		}
		var w Write
		now := time.Now().UTC()
		var keep *PendingRef
		var resume *Turn // the turn that was cut short and is worth continuing
		rewound := false
		for _, r := range pending {
			if r.Kind == "question" {
				// A question can still be answered: the answer goes in as a message.
				r.Answer = AnswerMessage
				if keep == nil {
					keep = &PendingRef{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt}
				}
			} else {
				r.Status, r.Answer = RequestExpired, AnswerNone
				r.Resolution = &Resolution{By: "host", At: now}
				if item, err := s.store.Item(ctx, r.ItemID); err != nil {
					return err
				} else if item != nil {
					item.Status, item.EndedAt = ItemInterrupted, &now
					w.Changes = append(w.Changes, item)
				}
			}
			w.Changes = append(w.Changes, r)
		}
		if sess.ActiveTurnID != nil {
			if turn, err := s.store.Turn(ctx, *sess.ActiveTurnID); err != nil {
				return err
			} else if turn != nil {
				if turn.Status == TurnStarting && unsent[sess.ID] {
					// The prompt never reached the harness, so nothing can have happened: it
					// goes back in the queue and is sent as if for the first time.
					turn.Status, rewound = TurnQueued, true
				} else {
					ok, err := s.continuable(ctx, sess, turn, len(pending))
					if err != nil {
						return err
					}
					if ok {
						resume = turn
					}
					turn.Status, turn.EndedAt = TurnInterrupted, &now
				}
				w.Changes = append(w.Changes, turn)
			}
		}
		for _, item := range open {
			if item.Type == "request" {
				continue // handled with its request above
			}
			item.Status, item.EndedAt = ItemInterrupted, &now
			w.Changes = append(w.Changes, item)
		}
		sess.ActiveTurnID, sess.Status, sess.PendingRequest, sess.BackgroundTasks = nil, StatusIdle, keep, []BackgroundTask{}
		w.Changes = append(w.Changes, touch(sess))
		if _, err := s.commit(ctx, w); err != nil {
			return err
		}
		if resume == nil && !rewound && len(queued) == 0 {
			continue
		}
		// A second write, so the interruption and the pick-up are two things a client sees.
		l := s.session(sess.ID)
		l.mu.Lock()
		err = l.load(ctx, s.store, sess.ID)
		var w2 Write
		var run func()
		if err == nil && resume == nil {
			// The turn put back in the queue, or one that was waiting behind the turn cut short.
			run, err = s.startQueued(ctx, sess, &w2)
		} else if err == nil {
			l.turnOrd++
			l.itemOrd++
			turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnStarting, Trigger: "continuation",
				ContinuationOf: &resume.ID, StartedAt: now}
			notice := &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: turn.ID, Ordinal: l.itemOrd, Type: "notice", Status: ItemCompleted,
				StartedAt: now, EndedAt: &now, Body: body(map[string]string{"text": "This machine restarted in the middle of a turn. Picking up where it left off.", "tone": "muted"})}
			sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
			w2.Changes = append(w2.Changes, turn, notice, touch(sess))
			run = s.startTurn(&w2, sess.ID, turn.ID, TurnInput{Text: ContinuationPrompt})
		}
		l.mu.Unlock()
		if err != nil {
			return err
		}
		if len(w2.Changes) == 0 {
			continue
		}
		if _, err := s.commit(ctx, w2); err != nil {
			return err
		}
		if run != nil {
			l.effects.push(run)
		}
	}
	return nil
}

// ContinuationPrompt is what a harness is told when a turn is picked up after a restart. The
// wording is T3 Code's, and the caution in it is the point: nothing in flight is ever replayed.
const ContinuationPrompt = "Continue where you left off. Your last turn was cut short, so a command or other action it started " +
	"may have finished or may still be running. Before you repeat one that changes state, confirm it did " +
	"not take effect and is not still running; if you cannot tell, say so instead of repeating it."

const (
	continuationWindow = 5 * time.Minute
	continuationLimit  = 3
)

// continuable says whether a turn cut short by a restart should be picked up without being
// asked: it was running, nobody had pressed stop, nothing was waiting on the user, the harness
// can resume the conversation, and this is not a session that keeps dying.
func (s *Service) continuable(ctx context.Context, sess *Session, turn *Turn, pending int) (bool, error) {
	if turn.Status != TurnRunning || pending > 0 || sess.ArchivedAt != nil || sess.NativeID == nil {
		return false, nil
	}
	if stopped, err := s.store.EffectSince(ctx, sess.ID, "turn.interrupt", turn.StartedAt); err != nil || stopped {
		return false, err
	}
	turns, err := s.store.Turns(ctx, sess.ID)
	if err != nil {
		return false, err
	}
	recent := 0
	for _, t := range turns {
		if t.Trigger == "continuation" && time.Since(t.StartedAt) < continuationWindow {
			recent++
		}
	}
	return recent < continuationLimit, nil
}
