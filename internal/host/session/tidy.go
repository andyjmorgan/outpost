package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Tidy-up (docs/contract.md, "Tidy-up"). Deleting a session removes the worktree this machine
// made for it, after the delete is saved and only when git agrees: never forced, so a worktree
// with changes, a locked one, one another session works in, or one whose session was still
// working is left where it is. Once a day the machine deletes completed sessions older than
// the account's setting, through the same delete. Named agents are never deleted. Branches
// stay, and so does each CLI's own transcript.

// The days a completed session may be kept for; 0 is for ever.
var tidyDays = []int64{0, 7, 14, 30, 90}

// Timings, variables so tests can shorten them.
var (
	tidyFirstRun = 10 * time.Minute // after start: a machine that was off catches up soon
	tidyEvery    = 24 * time.Hour
	tidyJitter   = time.Hour
	// tidyGrace: nothing is deleted sooner than this after the setting changes, so turning it
	// on or shortening it never takes a session at once.
	tidyGrace = 24 * time.Hour
	// tidyWaitExit is how long removal waits for the deleted session's process to exit.
	tidyWaitExit = 30 * time.Second
)

// tidyMaxPerRun caps one run's deletions.
const tidyMaxPerRun = 100

const (
	keyTidySetting    = "tidy.setting"
	keyTidyLastRun    = "tidy.lastRun"
	keyTidyBackfilled = "tidy.ownedBackfilled"
)

type tidySetting struct {
	Days      int64      `json:"days"`
	Revision  int64      `json:"revision"`
	ChangedAt *time.Time `json:"changedAt,omitempty"`
}

type tidyRun struct {
	At      time.Time `json:"at"`
	Deleted int       `json:"deleted"`
}

func (st tidySetting) wire(last *tidyRun) wire.TidyState {
	out := wire.TidyState{Days: st.Days, Revision: st.Revision}
	if st.ChangedAt != nil {
		out.ChangedAt = wire.Ptr(wire.Time(*st.ChangedAt))
	}
	if last != nil {
		out.LastRun = &wire.TidyRun{At: wire.Time(last.At), Deleted: int64(last.Deleted)}
	}
	return out
}

// getSetting reads key's value into v, and says whether there was one.
func (s *Store) getSetting(ctx context.Context, key string, v any) (bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM host_settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), v)
}

func (s *Store) setSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO host_settings (key, value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, string(raw))
	return err
}

// TidyState answers tidy.get.
func (s *Service) TidyState(ctx context.Context) (wire.TidyState, error) {
	s.tidyMu.Lock()
	defer s.tidyMu.Unlock()
	return s.tidyState(ctx)
}

func (s *Service) tidyState(ctx context.Context) (wire.TidyState, error) {
	var st tidySetting
	if _, err := s.store.getSetting(ctx, keyTidySetting, &st); err != nil {
		return wire.TidyState{}, err
	}
	var last tidyRun
	ok, err := s.store.getSetting(ctx, keyTidyLastRun, &last)
	if err != nil {
		return wire.TidyState{}, err
	}
	if !ok {
		return st.wire(nil), nil
	}
	return st.wire(&last), nil
}

// SetTidy answers tidy.set. A setting older than the one held is ignored.
func (s *Service) SetTidy(ctx context.Context, p wire.TidySetting) (wire.TidyState, error) {
	if !slices.Contains(tidyDays, p.Days) {
		return wire.TidyState{}, errf("invalid", "days must be 0, 7, 14, 30 or 90")
	}
	s.tidyMu.Lock()
	defer s.tidyMu.Unlock()
	var st tidySetting
	if _, err := s.store.getSetting(ctx, keyTidySetting, &st); err != nil {
		return wire.TidyState{}, err
	}
	if p.Revision < st.Revision || p.Revision == st.Revision && p.Days == st.Days {
		return s.tidyState(ctx)
	}
	if p.Days != st.Days {
		st.ChangedAt = ptr(time.Now().UTC())
	}
	st.Days, st.Revision = p.Days, p.Revision
	if err := s.store.setSetting(ctx, keyTidySetting, st); err != nil {
		return wire.TidyState{}, err
	}
	return s.tidyState(ctx)
}

func (s *Service) registerTidy(r *rpc.Router) {
	r.Handle(wire.MethodTidyGet, func(c *rpc.Call) (any, error) {
		st, err := s.TidyState(c.Ctx)
		return st, WireError(err)
	}, false)
	r.Handle(wire.MethodTidySet, rpc.Typed(func(c *rpc.Call, p *wire.TidySetting) (any, error) {
		st, err := s.SetTidy(c.Ctx, *p)
		return st, WireError(err)
	}), false)
}

// Sweep deletes the completed sessions that are due at now, and returns how many it deleted.
// A session is due once it has been complete for the setting's days, and never within a day of
// the setting changing. Named agents and sessions still being set up are never due.
func (s *Service) Sweep(ctx context.Context, now time.Time) (int, error) {
	s.tidyMu.Lock()
	var st tidySetting
	_, err := s.store.getSetting(ctx, keyTidySetting, &st)
	var last tidyRun
	ran := false
	if err == nil {
		ran, err = s.store.getSetting(ctx, keyTidyLastRun, &last)
	}
	s.tidyMu.Unlock()
	if err != nil || st.Days <= 0 {
		return 0, err
	}
	if ran && now.Before(last.At) {
		// The clock went back: what looks due may not be.
		s.Logf("sessions: tidy-up skipped: the clock is before the last run (%s)", last.At.Format(time.RFC3339))
		return 0, nil
	}
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return 0, err
	}
	keep := time.Duration(st.Days) * 24 * time.Hour
	var due []*Session
	for _, sess := range sessions {
		if sess.ArchivedAt == nil || sess.Agent != nil || sess.Preparation != nil {
			continue
		}
		at := sess.ArchivedAt.Add(keep)
		if st.ChangedAt != nil && st.ChangedAt.Add(tidyGrace).After(at) {
			at = st.ChangedAt.Add(tidyGrace)
		}
		if !now.Before(at) {
			due = append(due, sess)
		}
	}
	slices.SortFunc(due, func(a, b *Session) int { return a.ArchivedAt.Compare(*b.ArchivedAt) })
	if len(due) > tidyMaxPerRun {
		due = due[:tidyMaxPerRun]
	}
	deleted := 0
	for _, sess := range due {
		if s.closing.Load() {
			break
		}
		// Only if it is still complete since then: it may have been reopened since the list was read.
		args, _ := json.Marshal(map[string]any{"ifCompletedBy": sess.ArchivedAt.UTC().Format(time.RFC3339Nano)})
		if _, err := s.Execute(ctx, Command{ID: newID("cmd"), SessionID: sess.ID, Op: "session.delete", Args: args}); err != nil {
			s.Logf("sessions: tidy-up: %s: %v", sess.ID, err)
			continue
		}
		deleted++
	}
	s.tidyMu.Lock()
	defer s.tidyMu.Unlock()
	return deleted, s.store.setSetting(ctx, keyTidyLastRun, tidyRun{At: now.UTC(), Deleted: deleted})
}

// busy says whether a session was working, so its worktree is left alone when it is deleted.
func (sess *Session) busy() bool {
	return sess.Status == StatusStarting || sess.Status == StatusRunning || sess.Status == StatusWaiting || len(sess.BackgroundTasks) > 0
}

// tidyWorktree removes a deleted session's own worktree in the background, once its process
// has exited (exited closes then, or is nil). It leaves the folder where it is when the session
// was working, another session works in it, or git refuses.
func (s *Service) tidyWorktree(sess *Session, exited <-chan struct{}) {
	own := sess.OwnedWorktree
	if own == nil || s.RemoveWorktree == nil {
		return
	}
	if sess.busy() {
		s.Logf("session %s: left its worktree %s: it was working when it was deleted", sess.ID, own.Path)
		return
	}
	s.tidyWorkers.Add(1)
	go func() {
		defer s.tidyWorkers.Done()
		if exited != nil {
			select {
			case <-exited:
			case <-time.After(tidyWaitExit):
				s.Logf("session %s: left its worktree %s: its process did not exit", sess.ID, own.Path)
				return
			case <-s.tidyStop:
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if other, err := s.worksIn(ctx, own.Path); err != nil || other != "" {
			if err == nil {
				s.Logf("session %s: left its worktree %s: session %s works in it", sess.ID, own.Path, other)
			}
			return
		}
		if err := s.RemoveWorktree(ctx, own.Repo, own.Path); err != nil {
			s.Logf("session %s: left its worktree %s: %v", sess.ID, own.Path, err)
		}
	}()
}

// worksIn returns a session whose folder is path or inside it, or "" when there is none.
func (s *Service) worksIn(ctx context.Context, path string) (string, error) {
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return "", err
	}
	for _, o := range sessions {
		if o.Cwd == path || strings.HasPrefix(o.Cwd, path+string(filepath.Separator)) {
			return o.ID, nil
		}
	}
	return "", nil
}

// startTidy runs the tidy-up in the background from the first recovery until Close: it records
// which worktrees older sessions own, prunes git's records of worktrees whose folders are gone,
// and then sweeps once a day.
func (s *Service) startTidy() {
	s.tidyWorkers.Add(1)
	go func() {
		defer s.tidyWorkers.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-s.tidyStop
			cancel()
		}()
		s.backfillOwned(ctx)
		s.pruneWorktrees(ctx)
		wait := tidyFirstRun
		for {
			select {
			case <-s.tidyStop:
				return
			case <-time.After(wait):
			}
			if n, err := s.Sweep(ctx, time.Now()); err != nil {
				s.Logf("sessions: tidy-up: %v", err)
			} else if n > 0 {
				s.Logf("sessions: tidy-up deleted %d completed sessions", n)
			}
			wait = tidyEvery - tidyJitter + rand.N(2*tidyJitter+1)
		}
	}()
}

// stopTidy ends the tidy-up and waits for removals under way.
func (s *Service) stopTidy() {
	s.tidyStopOnce.Do(func() { close(s.tidyStop) })
	s.tidyWorkers.Wait()
}

// backfillOwned records, once, which worktrees sessions from before OwnedWorktree own: a session
// working in a worktree of its repository on its own branch, where this machine puts one. A
// folder someone started a session in by hand, or one made by another tool, is not such a
// worktree and stays unowned.
func (s *Service) backfillOwned(ctx context.Context) {
	if s.IsOwnWorktree == nil {
		return
	}
	var done bool
	if ok, err := s.store.getSetting(ctx, keyTidyBackfilled, &done); err != nil || ok {
		return
	}
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		g := sess.Git
		if sess.OwnedWorktree != nil || sess.Preparation != nil || g == nil || g.Worktree == nil || g.Branch == nil || *g.Worktree != sess.Cwd || g.Repo == sess.Cwd {
			continue
		}
		if !s.IsOwnWorktree(ctx, g.Repo, sess.Cwd, *g.Branch) {
			continue
		}
		if err := s.markOwned(ctx, sess.ID, &wire.SessionOwnedWorktree{Repo: g.Repo, Path: sess.Cwd, Branch: *g.Branch}); err != nil {
			s.Logf("session %s: recording its worktree: %v", sess.ID, err)
			return // tried again at the next start
		}
	}
	if ctx.Err() == nil {
		_ = s.store.setSetting(ctx, keyTidyBackfilled, true)
	}
}

func (s *Service) markOwned(ctx context.Context, id string, own *wire.SessionOwnedWorktree) error {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil || sess == nil || sess.OwnedWorktree != nil || sess.Cwd != own.Path {
		return err
	}
	sess.OwnedWorktree = own
	_, err = s.commit(ctx, Write{Changes: []any{sess}})
	return err
}

// pruneWorktrees drops git's records of worktrees whose folders are gone, in every repository a
// session's worktree belongs to and every GitHub clone the machine keeps.
func (s *Service) pruneWorktrees(ctx context.Context) {
	if s.PruneWorktrees == nil {
		return
	}
	repos := map[string]bool{}
	if sessions, err := s.store.Sessions(ctx); err == nil {
		for _, sess := range sessions {
			if sess.OwnedWorktree != nil {
				repos[sess.OwnedWorktree.Repo] = true
			}
		}
	}
	if s.Clones != nil {
		for _, c := range s.Clones() {
			repos[c] = true
		}
	}
	for repo := range repos {
		if ctx.Err() != nil {
			return
		}
		if err := s.PruneWorktrees(ctx, repo); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Logf("sessions: pruning worktrees of %s: %v", repo, err)
		}
	}
}
