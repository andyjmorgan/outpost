package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
)

// Busy counts what restarting the agent would cut short: sessions in the middle of a turn, and
// sessions waiting on the person (any open request: an approval, a question, a plan to review,
// a form to fill in). A session waiting on the person counts there and not as a turn.
func Busy(sessions []*Session) (turns, needYou int) {
	for _, s := range sessions {
		switch {
		case s.PendingRequest != nil || s.Status == StatusWaiting:
			needYou++
		case s.Status == StatusStarting || s.Status == StatusRunning:
			turns++
		}
	}
	return turns, needYou
}

// Busy is Busy over every session this service keeps.
func (s *Service) Busy(ctx context.Context) (turns, needYou int, err error) {
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return 0, 0, err
	}
	turns, needYou = Busy(sessions)
	return turns, needYou, nil
}

// BusyIn is Busy over the store at path, for a process other than the agent (`outpost-host
// update`). No store yet means no sessions.
func BusyIn(ctx context.Context, path string) (turns, needYou int, err error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	st, err := Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer st.Close()
	sessions, err := st.Sessions(ctx)
	if err != nil {
		return 0, 0, err
	}
	turns, needYou = Busy(sessions)
	return turns, needYou, nil
}
