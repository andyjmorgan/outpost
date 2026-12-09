package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The tidy-up of a deleted session's own worktree (session/tidy.go). Nothing here forces: git
// refuses a worktree with changes, and the folder is then left where it is.

// ownWorktreePath says whether path is where NewWorktree would put a worktree of repo: directly
// under the repository's WorktreesDir. Only such a folder is ever removed.
func ownWorktreePath(repo, path string) bool {
	if !filepath.IsAbs(repo) || !filepath.IsAbs(path) {
		return false
	}
	return filepath.Dir(filepath.Clean(path)) == filepath.Join(filepath.Clean(repo), WorktreesDir)
}

// RemoveWorktree removes a session's worktree with git worktree remove, never --force, run from
// the repository's main folder. Git refuses one with modified or untracked files, or a locked
// one, and its message is the error. A folder that is already gone has its record pruned.
func (s *Service) RemoveWorktree(ctx context.Context, repo, path string) error {
	if !ownWorktreePath(repo, path) {
		return fmt.Errorf("%s is not a worktree this machine made in %s", path, repo)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return s.PruneWorktrees(ctx, repo)
	}
	rc, _, msg, err := s.git(ctx, repo, Timeout, "worktree", "remove", path)
	if err != nil {
		return err
	}
	if rc != 0 {
		return errors.New(cut(strings.TrimSpace(msg), 500))
	}
	return nil
}

// PruneWorktrees drops git's records of repo's worktrees whose folders are gone. It touches no
// folder.
func (s *Service) PruneWorktrees(ctx context.Context, repo string) error {
	if _, err := os.Stat(repo); err != nil {
		return err
	}
	rc, _, msg, err := s.git(ctx, repo, Timeout, "worktree", "prune")
	if err != nil {
		return err
	}
	if rc != 0 {
		return errors.New(cut(strings.TrimSpace(msg), 500))
	}
	return nil
}

// IsOwnWorktree says whether path is a worktree of repo, checked out on branch, where
// NewWorktree puts one. It recognises the worktrees sessions were given before the machine
// recorded which were its own.
func (s *Service) IsOwnWorktree(ctx context.Context, repo, path, branch string) bool {
	if !ownWorktreePath(repo, path) || branch == "" {
		return false
	}
	rc, out, _, err := s.git(ctx, repo, Timeout, "worktree", "list", "--porcelain")
	if err != nil || rc != 0 {
		return false
	}
	want := realPath(path)
	var at string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			at = realPath(strings.TrimPrefix(line, "worktree "))
		case line == "branch refs/heads/"+branch && at == want:
			return true
		case line == "":
			at = ""
		}
	}
	return false
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// GitHubClones lists the GitHub clones the machine keeps (GitHubFolder).
func (s *Service) GitHubClones() []string {
	found, _ := filepath.Glob(filepath.Join(s.Fence.Home, GitHubReposDir, "*", "*", ".git"))
	out := make([]string, 0, len(found))
	for _, g := range found {
		out = append(out, filepath.Dir(g))
	}
	return out
}
