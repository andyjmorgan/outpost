//go:build unix

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session's own worktree is removed only when git agrees: a clean one goes, one with an
// edit or an untracked file stays with git's reason, and the branch always stays. A folder
// that is not where the machine puts worktrees is never touched.
func TestRemoveWorktreeNeverForces(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "one\n")
	r.commit("first")
	ctx := context.Background()
	repo, clean, err := r.svc.NewWorktree(ctx, r.dir, "topic/clean", "")
	if err != nil {
		t.Fatal(err)
	}
	_, edited, _ := r.svc.NewWorktree(ctx, r.dir, "topic/edited", "")
	_, untracked, _ := r.svc.NewWorktree(ctx, r.dir, "topic/untracked", "")
	if err := os.WriteFile(filepath.Join(edited, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(untracked, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !r.svc.IsOwnWorktree(ctx, repo, clean, "topic/clean") || r.svc.IsOwnWorktree(ctx, repo, clean, "topic/edited") {
		t.Fatal("IsOwnWorktree does not match the worktree to its branch")
	}
	if err := r.svc.RemoveWorktree(ctx, repo, clean); err != nil {
		t.Fatalf("a clean worktree: %v", err)
	}
	if _, err := os.Stat(clean); !os.IsNotExist(err) {
		t.Fatalf("the clean worktree is still there: %v", err)
	}
	for _, dirty := range []string{edited, untracked} {
		if err := r.svc.RemoveWorktree(ctx, repo, dirty); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("%s: removed, or refused without git's reason: %v", dirty, err)
		}
		if _, err := os.Stat(dirty); err != nil {
			t.Fatalf("%s was removed: %v", dirty, err)
		}
	}
	if got := r.run("branch", "--list", "topic/clean"); !strings.Contains(got, "topic/clean") {
		t.Fatalf("the branch went with the worktree: %q", got)
	}

	// The repository's own folder, and a folder elsewhere, are not worktrees it made.
	for _, p := range []string{repo, filepath.Join(r.home, "elsewhere")} {
		if err := r.svc.RemoveWorktree(ctx, repo, p); err == nil {
			t.Fatalf("removed %s", p)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "a.txt")); err != nil {
		t.Fatal("the repository's own checkout was touched")
	}
}

// A worktree whose folder is already gone has git's record of it pruned.
func TestRemoveWorktreeAlreadyGone(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "one\n")
	r.commit("first")
	ctx := context.Background()
	repo, path, err := r.svc.NewWorktree(ctx, r.dir, "gone", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.RemoveWorktree(ctx, repo, path); err != nil {
		t.Fatal(err)
	}
	if list := r.run("worktree", "list"); strings.Contains(list, "gone") {
		t.Fatalf("still recorded:\n%s", list)
	}
}

func TestGitHubClones(t *testing.T) {
	r := newRepo(t)
	clone := filepath.Join(r.home, GitHubReposDir, "acme", "widget")
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(r.home, GitHubReposDir, "acme", "not-a-clone"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := r.svc.GitHubClones(); len(got) != 1 || got[0] != clone {
		t.Fatalf("clones: %v", got)
	}
}
