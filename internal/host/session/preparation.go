package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type prepareWorktree func(context.Context, string, string, string, string, func(gitops.Progress) error) (string, string, error)

type Preparation struct {
	gitops.Progress
	Key         string    `json:"key"`
	Attempt     string    `json:"attempt"`
	Branch      string    `json:"branch"`
	From        string    `json:"from"`
	StartedAt   time.Time `json:"startedAt"`
	ReportedAt  time.Time `json:"reportedAt"`
	Error       string    `json:"error,omitempty"`
	FetchFailed bool      `json:"fetchFailed,omitempty"`
	// GitHub is owner/name when the worktree comes from a GitHub repository the machine
	// clones into its own folder; From is then that repository's branch.
	GitHub string `json:"github,omitempty"`
}

func (p *Preparation) stopped() bool { return p.Phase == "failed" || p.Phase == "cancelled" }

type worktreeDraft struct {
	SessionID string   `json:"sessionId"`
	Text      string   `json:"text"`
	Images    []string `json:"images"`
	MessageID string   `json:"messageId"`
}

func (s *Service) setupDraft(ctx context.Context, id string) (*worktreeDraft, error) {
	d, err := one(queryPayloads[worktreeDraft](ctx, s.store.db, "SELECT payload FROM worktree_drafts WHERE session_id=?", id))
	if err == nil && d == nil {
		err = errf("not_found", "no worktree draft for this session")
	}
	return d, err
}

// beginSetup holds the session lock until acceptance and worker registration are complete.
func (s *Service) beginSetup(ctx context.Context, l *live, sess *Session, w Write) (int64, error) {
	if s.closing.Load() {
		return 0, errf("unavailable", "host is shutting down")
	}
	p := sess.Preparation
	p.Attempt = newID("run")
	p.Progress = gitops.Progress{Phase: "preparing"}
	p.StartedAt = time.Now().UTC()
	p.ReportedAt = p.StartedAt
	p.Error, p.FetchFailed = "", false
	sess.Status, sess.LastError, sess.ArchivedAt = StatusStarting, nil, nil
	w.Changes = []any{touch(sess)}
	seq, err := s.commit(ctx, w)
	if err != nil {
		return 0, err
	}
	worker, cancel := context.WithCancel(context.Background())
	l.cancelSetup = cancel
	s.setupWorkers.Add(1)
	go func() {
		defer s.setupWorkers.Done()
		defer cancel()
		if err := s.runSetup(worker, l, sess.ID, sess.Cwd, *p); err != nil {
			s.Logf("session %s: worktree setup: %v", sess.ID, err)
		}
	}()
	return seq, nil
}

func (s *Service) setupCommand(ctx context.Context, l *live, sess *Session, cmd Command, may Allowed, w Write) (int64, error) {
	var a struct {
		Attempt            string
		Branch, From, Text *string
	}
	if err := json.Unmarshal(cmd.Args, &a); err != nil {
		return 0, errf("invalid", "bad setup arguments")
	}
	p := sess.Preparation
	if a.Attempt != p.Attempt {
		return 0, errf("conflict", "setup has changed; refresh its progress")
	}
	if cmd.Op == "worktree.cancel" {
		if p.stopped() || p.Phase == "finalizing" || l.cancelSetup == nil {
			return 0, errf("conflict", "setup can no longer be cancelled")
		}
		p.Phase = "cancelling"
		w.Changes = []any{touch(sess)}
		seq, err := s.commit(ctx, w)
		if err == nil {
			l.cancelSetup()
		}
		return seq, err
	}
	if !p.stopped() {
		return 0, errf("conflict", "setup is still running")
	}
	if s.Prepare == nil || (p.GitHub != "" && s.PrepareGitHub == nil) {
		return 0, errf("unavailable", "worktree setup unavailable")
	}
	if sess.Mode == ModeFullAccess && !may.FullAccess {
		return 0, errNoFullAccess
	}
	d, err := s.setupDraft(ctx, sess.ID)
	if err != nil {
		return 0, err
	}
	if err := s.attach(d.Images, may); err != nil {
		return 0, err
	}
	if a.Branch != nil {
		if strings.TrimSpace(*a.Branch) == "" {
			return 0, errf("invalid", "a worktree needs a branch name")
		}
		p.Branch = strings.TrimSpace(*a.Branch)
	}
	if a.From != nil {
		p.From = strings.TrimSpace(*a.From)
	}
	if a.Text != nil {
		d.Text = *a.Text
	}
	w.Draft = d
	return s.beginSetup(ctx, l, sess, w)
}

func (s *Service) runSetup(ctx context.Context, l *live, id, folder string, run Preparation) error {
	dbctx := context.Background()
	report := func(progress gitops.Progress) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		sess, err := s.store.Session(dbctx, id)
		if err != nil {
			return err
		}
		if sess == nil || sess.Preparation == nil || sess.Preparation.Attempt != run.Attempt {
			return errors.New("setup was replaced")
		}
		p := sess.Preparation
		if p.Phase == "cancelling" {
			return context.Canceled
		}
		p.Progress = progress
		p.ReportedAt = time.Now().UTC()
		_, err = s.commit(dbctx, Write{Changes: []any{touch(sess)}})
		if err == nil && progress.Phase == "finalizing" {
			l.cancelSetup = nil
		}
		return err
	}
	var repo, path string
	var setupErr error
	if run.GitHub != "" {
		repo, path, setupErr = s.PrepareGitHub(ctx, run.GitHub, run.From, run.Branch, run.Key, report)
	} else {
		repo, path, setupErr = s.Prepare(ctx, folder, run.Branch, run.From, run.Key, report)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cancelSetup = nil
	sess, err := s.store.Session(dbctx, id)
	if err != nil || sess == nil || sess.Preparation == nil || sess.Preparation.Attempt != run.Attempt {
		return err
	}
	p := sess.Preparation
	var w Write
	var after []func()
	if setupErr == nil && p.Phase != "cancelling" {
		d, err := s.setupDraft(dbctx, id)
		if err != nil {
			return err
		}
		sess.Cwd, sess.Git, sess.Preparation, sess.Status = path, &Git{Repo: repo, Branch: &p.Branch, Worktree: &path}, nil, StatusIdle
		sess.OwnedWorktree = &wire.SessionOwnedWorktree{Repo: repo, Path: path, Branch: p.Branch}
		w.ClearDraft = id
		if strings.TrimSpace(d.Text) != "" || len(d.Images) > 0 {
			after, setupErr = s.planSend(dbctx, l, sess, &w, TurnInput{Text: d.Text, Images: d.Images, MessageID: d.MessageID}, "")
		} else {
			w.Changes = []any{touch(sess)}
		}
	}
	if setupErr != nil || p.Phase == "cancelling" {
		sess.Preparation, sess.Cwd, sess.Git = p, folder, nil
		if p.Phase == "cancelling" && !errors.Is(setupErr, gitops.ErrCleanup) {
			p.Phase, sess.Status = "cancelled", StatusIdle
		} else {
			p.FetchFailed = p.Phase == "fetch" || p.Phase == "import" || p.Phase == "clone"
			p.Error, p.Phase, sess.Status = setupErr.Error(), "failed", StatusFailed
			if ctx.Err() != nil && !errors.Is(setupErr, gitops.ErrCleanup) {
				p.Error = "The host stopped during setup. Your draft is saved."
				p.FetchFailed = false
			}
		}
		w = Write{Changes: []any{touch(sess)}}
		after = nil
	}
	if _, err := s.commit(dbctx, w); err != nil {
		l.loaded = false
		return err
	}
	// Recovery delivers the committed pending turn after a shutdown.
	if s.closing.Load() {
		return nil
	}
	for _, f := range after {
		l.effects.push(f)
	}
	return nil
}
