package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Only GitHub identities go into a tag change. Checkout locations stay in the session snapshot.
type repositoryTags struct {
	sessionID          string
	GitHubRepositories []string                  `json:"githubRepositories"`
	PullRequests       []wire.SessionPullRequest `json:"pullRequests"`
}

func (sess *Session) repositoryTags() repositoryTags {
	return repositoryTags{sessionID: sess.ID, GitHubRepositories: wire.GitHubRepositories(sess.Repositories), PullRequests: append([]wire.SessionPullRequest{}, sess.PullRequests...)}
}

func (w *Write) noteRepositoryTags(sess *Session, before repositoryTags) {
	after := sess.repositoryTags()
	if !slices.Equal(before.GitHubRepositories, after.GitHubRepositories) || !slices.Equal(before.PullRequests, after.PullRequests) {
		w.Changes = append(w.Changes, after)
	}
}

func (s *Service) seedRepositories(ctx context.Context, sess *Session, github string) {
	if github != "" {
		sess.Repositories = []wire.SessionRepository{{Root: ptr(sess.Cwd), Github: &github}}
		return
	}
	if s.Repository == nil {
		return
	}
	sess.Repositories = []wire.SessionRepository{}
	repo := s.Repository(ctx, sess.Cwd)
	if repo == nil && sess.Git != nil && sess.Git.Worktree != nil && sess.Git.Repo != sess.Cwd {
		// The session's own worktree may already have been cleaned up.
		repo = s.Repository(ctx, sess.Git.Repo)
	}
	sess.addRepository(repo)
}

func (sess *Session) addRepository(repo *wire.SessionRepository) bool {
	if repo == nil {
		return false
	}
	local, remote := -1, -1
	for i, known := range sess.Repositories {
		if repo.Root != nil && known.Root != nil && *known.Root == *repo.Root {
			if repo.Github == nil {
				return false
			}
			if known.Github == nil {
				local = i
			}
		}
		if known.Github != nil && repo.Github != nil && strings.EqualFold(*known.Github, *repo.Github) {
			remote = i
		}
	}
	if local >= 0 {
		// An origin was added to a local-only checkout. Two existing entries may now
		// identify the same repository. Keep its earliest place in discovery order.
		sess.Repositories[local] = *repo
		if remote >= 0 {
			last := max(local, remote)
			sess.Repositories[min(local, remote)].Root = repo.Root
			sess.Repositories = slices.Delete(sess.Repositories, last, last+1)
		}
		return true
	}
	if remote >= 0 {
		if sess.Repositories[remote].Root == nil && repo.Root != nil {
			sess.Repositories[remote].Root = repo.Root
			return true
		}
		return false
	}
	sess.Repositories = append(sess.Repositories, *repo)
	return true
}

// Both harness adapters report successful file edits in the same item shape. Resolve
// the parent directory so a deleted file still identifies its checkout.
func (s *Service) recordEdits(ctx context.Context, sess *Session, item *Item, seen map[string]bool) bool {
	if s.Repository == nil || item.Type != "file_change" || item.Status != ItemCompleted {
		return false
	}
	var body struct {
		Changes []struct{ Path string } `json:"changes"`
	}
	if json.Unmarshal(item.Body, &body) != nil {
		return false
	}
	if seen == nil {
		seen = make(map[string]bool)
	}
	changed := false
	for _, edit := range body.Changes {
		if edit.Path == "" {
			continue
		}
		path := edit.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(sess.Cwd, path)
		}
		dir := filepath.Dir(path)
		if !seen[dir] {
			seen[dir] = true
			if sess.addRepository(s.Repository(ctx, dir)) {
				changed = true
			}
		}
	}
	return changed
}

// Restore missing tags in transcript order, even when a PR in one repo precedes
// the first edit in another. Read only paths for edits, never historical diffs.
func (s *Service) restoreTags(ctx context.Context, sess *Session, repos, pulls bool) error {
	before := sess.repositoryTags()
	if repos {
		var github string
		if sess.Preparation != nil {
			github = sess.Preparation.GitHub
		}
		s.seedRepositories(ctx, sess, github)
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT json_extract(payload,'$.type'),
		CASE json_extract(payload,'$.type')
			WHEN 'command' THEN json_extract(payload,'$.body')
			ELSE json_object('changes', (SELECT json_group_array(json_object('path', json_extract(value,'$.path')))
				FROM json_each(items.payload,'$.body.changes') WHERE json_type(value,'$.path')='text'))
		END FROM items WHERE session_id=? AND status='completed' AND (
			(? AND json_extract(payload,'$.type')='file_change') OR
			(? AND json_extract(payload,'$.type')='command' AND instr(json_extract(payload,'$.body.output'),'https://github.com/') > 0)
		) ORDER BY ordinal`, sess.ID, repos, pulls)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		item := Item{Status: ItemCompleted}
		var payload string
		if err := rows.Scan(&item.Type, &payload); err != nil {
			return err
		}
		item.Body = json.RawMessage(payload)
		if item.Type == "command" {
			sess.recordPullCommand(&item)
		} else {
			s.recordEdits(ctx, sess, &item, seen)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !repos && slices.Equal(before.PullRequests, sess.PullRequests) {
		return nil
	}
	w := Write{Changes: []any{sess}}
	w.noteRepositoryTags(sess, before)
	_, err = s.commit(ctx, w)
	return err
}
