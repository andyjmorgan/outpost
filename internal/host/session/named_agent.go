package session

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"time"
)

type AgentSettings struct {
	Name      string  `json:"name"`
	Job       string  `json:"job"`
	IconURL   string  `json:"iconUrl"`
	IconColor *string `json:"iconColor,omitempty"`
	Harness   string  `json:"harness"`
	Revision  string  `json:"revision"`
	Mode      string  `json:"mode,omitempty"`
	Plan      *bool   `json:"plan,omitempty"`
	Model     *string `json:"model,omitempty"`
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
	w := Write{AgentDocument: &AgentDocument{ID: id, Document: document}}
	if sess == nil {
		if settings.Revision != "" {
			return nil, errf("not_found", "this agent no longer exists")
		}
		sess = &Session{ID: id, Harness: settings.Harness, Cwd: cwd, Mode: ModeAsk, Status: StatusIdle, CreatedAt: time.Now().UTC(), BackgroundTasks: []BackgroundTask{}, External: adapter.Capabilities().External}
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
		if plan && settings.Harness != HarnessClaude && settings.Harness != HarnessAntigravity && settings.Harness != HarnessGrok {
			return nil, errf("invalid", "Plan is only available for Claude Code, Gemini and Grok")
		}
	}
	if err := checkPolicy(adapter, mode, plan); err != nil {
		return nil, err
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
		if mode == sess.Mode && plan == sess.Plan && model == currentModel && *sess.Title == settings.Name && sess.Agent.Job == settings.Job && sess.Agent.IconURL == settings.IconURL && sess.Agent.IconColor == iconColor {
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
	w.Changes = []any{touch(sess)}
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
	tokens, err := s.store.strings(ctx, `SELECT token FROM agent_pending_wakes WHERE session_id=?
		UNION ALL SELECT token FROM agent_schedules WHERE session_id=?
		UNION ALL SELECT token FROM session_reminders WHERE session_id=?`, id, id, id)
	if err != nil {
		return err
	}
	doc, err := s.store.agentDocument(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := unpublish(); err != nil {
		return err
	}
	if _, err := s.commit(ctx, Write{Changes: []any{Removed{SessionID: id}}}); err != nil {
		l.loaded = false
		if doc != "" {
			err = errors.Join(err, restore(doc))
		}
		return err
	}
	if rt := l.rt; rt != nil {
		l.rt = nil
		l.effects.push(func() { _ = rt.Close() })
	}
	l.loaded, l.keys = false, map[string]string{}
	for _, token := range tokens {
		if s.ChangeWake != nil {
			// Best effort: an orphaned timer that still fires finds no wake and does nothing.
			_ = s.ChangeWake(ctx, token, nil)
		}
	}
	return nil
}
