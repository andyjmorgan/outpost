package session

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"
)

type AgentSettings struct {
	Name      string  `json:"name"`
	Job       string  `json:"job"`
	IconURL   string  `json:"iconUrl"`
	IconColor *string `json:"iconColor,omitempty"`
	Harness   string  `json:"harness"`
	Revision  string  `json:"revision"`
	Cwd       *string `json:"cwd,omitempty"`
	Mode      string  `json:"mode,omitempty"`
	Plan      *bool   `json:"plan,omitempty"`
	Model     *string `json:"model,omitempty"`
	// StartMode is the mode a new agent gets when Mode is empty; an agent that exists keeps its
	// own. Empty is Ask.
	StartMode string `json:"-"`
}

type AgentDocument struct {
	ID       string
	Document string
}

func (s *Store) agentDocument(ctx context.Context, id string) (string, error) {
	var doc string
	err := s.db.QueryRowContext(ctx, "SELECT document FROM agent_documents WHERE session_id=?", id).Scan(&doc)
	return doc, err
}

// EachAgentDocument restores the local AGENT.md mirrors after an interrupted save.
// A profile, its permanent chat and the exact document for that revision commit together.
func (s *Service) EachAgentDocument(ctx context.Context, visit func(id, document string) error) error {
	rows, err := s.store.db.QueryContext(ctx, "SELECT session_id, document FROM agent_documents")
	if err != nil {
		return err
	}
	defer rows.Close()
	var restoreErr error
	for rows.Next() {
		var id, doc string
		if err := rows.Scan(&id, &doc); err != nil {
			return err
		}
		restoreErr = errors.Join(restoreErr, visit(id, doc))
	}
	return errors.Join(restoreErr, rows.Err())
}

// SaveAgent creates or edits the permanent session. A matching revision guards edits
// from another browser. Replaying a save with the same content is harmless.
func (s *Service) SaveAgent(ctx context.Context, id, cwd string, settings AgentSettings, document string) (*Session, error) {
	return s.saveAgent(ctx, id, cwd, settings, document, nil)
}

func (s *Service) saveAgent(ctx context.Context, id, home string, settings AgentSettings, document string, archive *agentImport) (*Session, error) {
	adapter := s.adapter(settings.Harness, "")
	if adapter == nil {
		return nil, errf("invalid", "unknown agent harness")
	}
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return nil, err
	}
	if archive != nil && sess != nil {
		return nil, errf("conflict", "a session with this ID already exists on this machine")
	}
	cwd := home
	if sess != nil {
		cwd = sess.Cwd
	}
	if settings.Cwd != nil {
		cwd = cmp.Or(*settings.Cwd, home)
	}
	if sess == nil || cwd != sess.Cwd {
		if !filepath.IsAbs(cwd) {
			return nil, errf("invalid", "choose an absolute folder for this agent")
		}
		if s.Folder != nil {
			if cwd, err = s.Folder(cwd); err != nil {
				return nil, err
			}
		}
	}
	w := Write{AgentDocument: &AgentDocument{ID: id, Document: document}}
	if sess == nil {
		if settings.Revision != "" {
			return nil, errf("not_found", "this agent no longer exists")
		}
		sess = &Session{ID: id, Harness: settings.Harness, Cwd: cwd, Mode: cmp.Or(settings.StartMode, ModeAsk), Status: StatusIdle, CreatedAt: time.Now().UTC(), BackgroundTasks: []BackgroundTask{}, External: adapter.Capabilities().External}
		s.seedRepositories(ctx, sess, "")
		w.Creates = []string{id}
	} else if sess.Agent == nil || sess.Harness != settings.Harness {
		return nil, errf("conflict", "this identity already belongs to another conversation")
	}
	currentModel := ""
	if sess.Model != nil {
		currentModel = *sess.Model
	}
	mode := cmp.Or(settings.Mode, sess.Mode)
	if !validMode(mode) {
		return nil, errf("invalid", "unknown permission mode %q", mode)
	}
	plan := sess.Plan
	if settings.Plan != nil {
		plan = *settings.Plan
		if plan && settings.Harness != HarnessClaude && settings.Harness != HarnessAntigravity && settings.Harness != HarnessGrok && settings.Harness != HarnessOpenCode && settings.Harness != HarnessPi {
			return nil, errf("invalid", "Plan is only available for Claude Code, Gemini, Grok, OpenCode and Pi")
		}
	}
	model := currentModel
	if settings.Model != nil {
		model = *settings.Model
	}
	iconColor := ""
	if settings.IconColor != nil {
		iconColor = *settings.IconColor
	} else if sess.Agent != nil {
		iconColor = sess.Agent.IconColor
	}
	if sess.Agent != nil {
		if cwd == sess.Cwd && mode == sess.Mode && plan == sess.Plan && model == currentModel && *sess.Title == settings.Name && sess.Agent.Job == settings.Job && sess.Agent.IconURL == settings.IconURL && sess.Agent.IconColor == iconColor {
			current, err := s.store.agentDocument(ctx, id)
			if err != nil {
				return nil, err
			}
			if current == document {
				return sess, nil
			}
		}
		if sess.Agent.Revision != settings.Revision {
			return nil, errf("conflict", "the profile changed; reopen the editor to load the latest version")
		}
	}
	if cwd != sess.Cwd {
		if err := s.requireIdle(ctx, sess); err != nil {
			return nil, err
		}
		through, _, err := s.store.MaxOrdinals(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := l.stopRuntime(); err != nil {
			return nil, err
		}
		l.keys = map[string]string{}
		// Native transcripts may be tied to the old folder. Keep the Outpost chat,
		// and start a new CLI conversation in the selected folder.
		sess.Agent.HistoryThrough = through
		sess.Cwd, sess.NativeID, sess.ContextUsage = cwd, nil, nil
		before := sess.repositoryTags()
		sess.Git, sess.Repositories, sess.PullRequests = nil, nil, nil
		s.seedRepositories(ctx, sess, "")
		w.noteRepositoryTags(sess, before)
		w.agentTransfer = &agentTransfer{id: id, resetNative: true}
	}
	sess.Mode, sess.Plan = mode, plan
	sess.Model = nil
	if model != "" {
		sess.Model = &model
	}
	if sess.Agent == nil {
		sess.Agent = &AgentProfile{}
	}
	sess.Agent.Job, sess.Agent.IconURL, sess.Agent.IconColor = settings.Job, settings.IconURL, iconColor
	sess.Agent.Revision = newID("rev")
	sess.Title, sess.TitleBy = &settings.Name, "user"
	if archive != nil {
		archive.restore(sess, &w)
		l.loaded = false
	}
	w.Changes = append(w.Changes, touch(sess))
	_, err = s.commit(ctx, w)
	return sess, err
}

// setFavorite changes only navigation metadata. Publish the session without advancing its
// last activity time or invalidating an open profile editor's revision.
func (s *Service) setFavorite(ctx context.Context, id, action string) error {
	if id == "" || (action != "add" && action != "remove" && action != "import") {
		return errf("invalid", "choose a sessionId and an action of add, remove or import")
	}
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil {
		return errf("not_found", "choose a named agent's permanent session")
	}
	a := sess.Agent
	switch action {
	case "remove":
		if a.FavoriteCleared {
			return nil
		}
		a.FavoritedAt, a.FavoriteCleared = nil, true
	case "add", "import":
		if a.FavoritedAt != nil || (action == "import" && a.FavoriteCleared) {
			return nil
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		a.FavoritedAt, a.FavoriteCleared = &now, false
	}
	_, err = s.commit(ctx, Write{Changes: []any{sess}})
	return err
}

// ReadAgent reads the profile and prompt under the session lock, so the editor
// gets one revision even when two devices open and save it at once.
func (s *Service) ReadAgent(ctx context.Context, id string) (*Session, string, error) {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil || sess == nil || sess.Agent == nil {
		return nil, "", err
	}
	doc, err := s.store.agentDocument(ctx, id)
	return sess, doc, err
}

// DeleteAgent removes a named agent: its permanent chat, profile document, pending wake and
// schedule commit away together, then its process is let go and the cloud timers cancelled. unpublish
// runs first, under the lock: if the commit then fails, or the machine stops, the surviving
// document restores the file on the next start. A non-empty revision must be the profile's
// current one, checked under the lock.
func (s *Service) DeleteAgent(ctx context.Context, id, revision string, unpublish func() error, restore func(document string) error) error {
	return s.deleteAgent(ctx, id, revision, "", unpublish, restore)
}

func (s *Service) FinishMove(ctx context.Context, id, snapshot string, unpublish func() error, restore func(document string) error) error {
	if snapshot == "" {
		return errf("invalid", "a move needs a backup snapshot")
	}
	return s.deleteAgent(ctx, id, "", snapshot, unpublish, restore)
}

func (s *Service) deleteAgent(ctx context.Context, id, revision, snapshot string, unpublish func() error, restore func(document string) error) error {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil {
		return err
	}
	if sess == nil || sess.Agent == nil {
		return errf("not_found", "this agent no longer exists")
	}
	if revision != "" && sess.Agent.Revision != revision {
		return errf("conflict", "the profile changed; read it again before deleting")
	}
	if sess.Preparation != nil && !sess.Preparation.stopped() {
		return errf("conflict", "cancel worktree setup first")
	}
	// The cloud timers of its wakes, its schedule and a reminder set on its chat.
	tokens, err := s.store.timerTokens(ctx, id)
	if err != nil {
		return err
	}
	doc, err := s.store.agentDocument(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if snapshot != "" {
		_, current, err := s.backupLocked(ctx, sess, doc)
		if err != nil {
			return err
		}
		if snapshot != current {
			return errf("conflict", "the source agent changed during the move")
		}
	}
	if err := unpublish(); err != nil {
		return err
	}
	// Its questions go with it: an open one is withdrawn by the agent being gone.
	questions, _ := s.store.SessionQuestionIDs(ctx, id)
	if _, err := s.commit(ctx, Write{Changes: []any{Removed{SessionID: id}}}); err != nil {
		l.loaded = false
		if doc != "" {
			err = errors.Join(err, restore(doc))
		}
		return err
	}
	s.questionsGone(questions)
	if rt := l.rt; rt != nil {
		l.rt = nil
		l.effects.push(func() { _ = rt.Close() })
	}
	l.loaded, l.keys = false, map[string]string{}
	s.withdraw(ctx, tokens...)
	return nil
}
