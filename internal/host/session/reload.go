package session

import (
	"context"
	"time"
)

// ReloadCapability names both the command and the feature advertised to clients.
const ReloadCapability = "session.reload"

// reload is called under the session lock, so a concurrent send or scheduled wake either
// starts first (and the reload is refused) or goes to the replacement after it is ready.
func (s *Service) reload(ctx context.Context, l *live, sess *Session) error {
	switch {
	case sess.PendingRequest != nil || sess.Status == StatusWaiting:
		return errf("conflict", "answer or dismiss the pending request before reloading")
	case sess.ActiveTurnID != nil || isActive(sess):
		return errf("conflict", "wait for the current turn to finish or stop it before reloading")
	case len(sess.BackgroundTasks) > 0:
		return errf("conflict", "wait for background work to finish or stop it before reloading")
	}
	// A background sub-agent can outlive its turn and be visible only as an open item.
	open, err := s.store.OpenItems(ctx, sess.ID)
	if err != nil {
		return err
	}
	if len(open) != 0 {
		return errf("conflict", "wait for background work to finish or stop it before reloading")
	}
	if err := l.stopRuntime(); err != nil {
		return err
	}
	_, err = s.ensureRuntime(ctx, l, sess, "")
	return err
}

func (l *live) stopRuntime() error {
	if l.rt == nil {
		return nil
	}
	if err := l.rt.Close(); err != nil {
		return err
	}
	l.retiring, l.rt = l.rt.Done(), nil
	return nil
}

// Keep the exit signal across a timeout. A later send, inspect or reload must still wait
// before it can open a second writer on the same native transcript.
func (l *live) waitForExit(ctx context.Context) error {
	if l.retiring == nil {
		return nil
	}
	select {
	case <-l.retiring:
		l.retiring = nil
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errf("unavailable", "the previous harness has not exited yet; try again shortly")
	}
}
