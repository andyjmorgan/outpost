package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session's worktree goes under the repository's main folder on a new branch, wherever in
// the repository it was asked for, and a name that cannot be a branch is refused before git
// is given it.
func TestNewWorktreeForASession(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "one\n")
	r.commit("first")
	sub := filepath.Join(r.dir, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	repo, path, err := r.svc.NewWorktree(ctx, sub, "claude/try-it", "")
	if err != nil {
		t.Fatal(err)
	}
	main, _ := filepath.EvalSymlinks(r.dir)
	if repo != main || path != filepath.Join(main, WorktreesDir, "try-it") {
		t.Fatalf("repo %q, path %q", repo, path)
	}
	if got := r.git(path, "rev-parse", "--abbrev-ref", "HEAD"); got != "claude/try-it" {
		t.Fatalf("the worktree is on %q", got)
	}

	// Asked from inside that worktree, the next one still goes beside it under the main folder.
	repo, second, err := r.svc.NewWorktree(ctx, path, "next", "main")
	if err != nil || repo != main || second != filepath.Join(main, WorktreesDir, "next") {
		t.Fatalf("from a linked worktree: %q %q %v", repo, second, err)
	}

	for name, try := range map[string][3]string{
		"a branch that is there already": {sub, "claude/try-it", ""},
		"a name like an option":          {sub, "--force", ""},
		"a name git refuses":             {sub, "bad..name", ""},
		"a source like an option":        {sub, "fine", "--orphan"},
		"a folder outside a repository":  {r.home, "fine", ""},
	} {
		if _, p, err := r.svc.NewWorktree(ctx, try[0], try[1], try[2]); err == nil {
			t.Errorf("%s: made %s", name, p)
		}
	}
	if list := r.run("worktree", "list"); strings.Count(list, "\n") != 2 {
		t.Fatalf("worktrees after the refusals:\n%s", list)
	}
}
