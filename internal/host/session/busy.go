package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
)

// Activity is what restarting the agent would cut short.
type Activity struct {
	// Turns counts sessions in the middle of a turn; NeedYou sessions waiting on the person (any
	// open request: an approval, a question, a plan to review, a form to fill in). A session
	// waiting on the person counts there and not as a turn.
	Turns, NeedYou int
	// Background counts the tasks sessions left running beside the conversation (background
	// shells and sub-agents), whatever their session is doing: a restart stops them. A completed
	// (archived) session's are not counted: completing it stopped them, and a list an older
	// host left behind is cleared when the agent next starts.
	Background int
}

// Busy counts what restarting the agent would cut short.
func Busy(sessions []*Session) (a Activity) {
	for _, s := range sessions {
		switch {
		case s.PendingRequest != nil || s.Status == StatusWaiting:
			a.NeedYou++
		case s.Status == StatusStarting || s.Status == StatusRunning:
			a.Turns++
		}
		if s.ArchivedAt == nil {
			a.Background += len(s.BackgroundTasks)
		}
	}
	return a
}

// Busy is Busy over every session this service keeps.
func (s *Service) Busy(ctx context.Context) (Activity, error) {
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return Activity{}, err
	}
	return Busy(sessions), nil
}

// BusyIn is Busy over the store at path, for a process other than the agent (`outpost-host
// update`). No store yet means no sessions.
func BusyIn(ctx context.Context, path string) (Activity, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return Activity{}, nil
	}
	st, err := Open(path)
	if err != nil {
		return Activity{}, err
	}
	defer st.Close()
	sessions, err := st.Sessions(ctx)
	if err != nil {
		return Activity{}, err
	}
	return Busy(sessions), nil
}
