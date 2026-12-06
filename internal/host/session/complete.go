package session

import (
	"context"
	"time"
)

// planComplete settles work in the same write as the archive. Closing the runtime afterwards
// ignores its remaining events, so the record must already say that nothing is running or
// waiting to be sent. History, including unsent messages, stays available when reopened.
func (s *Service) planComplete(ctx context.Context, l *live, sess *Session, w *Write) error {
	if sess.ActiveTurnID != nil {
		if err := s.settle(ctx, sess, w, TurnInterrupted, nil, nil, true); err != nil {
			return err
		}
	} else if err := s.closeItems(ctx, sess, w, TurnInterrupted, true); err != nil {
		return err
	}
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, turn := range queued {
		turn.Status, turn.EndedAt = TurnInterrupted, &now
		w.Changes = append(w.Changes, turn)
	}
	effects, err := s.store.PendingEffects(ctx)
	if err != nil {
		return err
	}
	for _, effect := range effects {
		if effect.SessionID == sess.ID {
			if effect.Kind == "subagent.send" {
				if err := s.recoverChildSend(ctx, l, sess, effect, w); err != nil {
					return err
				}
				continue
			}
			w.Finish = append(w.Finish, Finished{ID: effect.ID, Status: EffectCancelled})
		}
	}
	sess.Status, sess.ActiveTurnID, sess.PendingRequest = StatusIdle, nil, nil
	sess.retireAll()
	w.ClearWakes = sess.ID
	w.Changes = append(w.Changes, touch(sess))
	return nil
}
