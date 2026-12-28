package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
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

// HarnessBusy says whether a session of harness is working: in a turn, waiting on the person or
// running a background task. Updating that CLI waits until none is.
func (s *Service) HarnessBusy(ctx context.Context, harness string) (bool, error) {
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return false, err
	}
	return HarnessBusy(sessions, harness), nil
}

// HarnessBusy is Service.HarnessBusy over sessions.
func HarnessBusy(sessions []*Session, harness string) bool {
	var of []*Session
	for _, sess := range sessions {
		if sess.Harness == harness {
			of = append(of, sess)
		}
	}
	a := Busy(of)
	return a.Turns+a.NeedYou+a.Background > 0
}

// BusyNames names the sessions Busy counts, for a person: each one's title, or its harness and
// the start of its id when it has none.
func BusyNames(sessions []*Session) []string {
	var names []string
	for _, s := range sessions {
		busy := s.PendingRequest != nil || s.Status == StatusWaiting || s.Status == StatusStarting || s.Status == StatusRunning ||
			(s.ArchivedAt == nil && len(s.BackgroundTasks) > 0)
		if !busy {
			continue
		}
		name := ""
		if s.Title != nil {
			name = strings.TrimSpace(*s.Title)
		}
		if name == "" {
			id := s.ID
			if len(id) > 8 {
				id = id[:8]
			}
			name = s.Harness + " " + id
		}
		names = append(names, name)
	}
	return names
}

// BusyIn is Busy over the store at path, for a process other than the agent (`outpost-host
// update`), with BusyNames. No store yet means no sessions.
func BusyIn(ctx context.Context, path string) (Activity, []string, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return Activity{}, nil, nil
	}
	st, err := Open(path)
	if err != nil {
		return Activity{}, nil, err
	}
	defer st.Close()
	sessions, err := st.Sessions(ctx)
	if err != nil {
		return Activity{}, nil, err
	}
	return Busy(sessions), BusyNames(sessions), nil
}
