//go:build unix

// They compare git's output byte for byte, which Git for Windows changes (line endings, paths).

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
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

func TestPublishedMainPreservesActiveCheckout(t *testing.T) {
	r := newRepo(t)
	r.write("file", "base\n")
	r.commit("base")
	r.run("remote", "add", "upstream", "../remote.git")
	r.run("push", "-u", "upstream", "main:trunk")
	other := filepath.Join(r.home, "other")
	r.git(r.home, "clone", "-b", "trunk", "remote.git", other)
	r.git(other, "commit", "--allow-empty", "-m", "published")
	r.git(other, "push")
	published := r.git(other, "rev-parse", "HEAD")

	r.write("file", "local commit\n")
	local := r.commit("agent's commit")
	r.write("file", "staged edit\n")
	r.run("add", "file")
	r.write("file", "unfinished edit\n")
	snapshot := func() string {
		return strings.Join([]string{r.run("rev-parse", "HEAD", "upstream/trunk"), r.run("ls-files", "--stage"), r.run("diff", "--", "file")}, "\n")
	}
	before := snapshot()
	fetchHead := filepath.Join(r.dir, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHead, []byte("another fetch\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := r.svc.Branches(r.call, &wire.GitCwdParams{Cwd: r.dir})
	if err != nil || wire.Val(info.PublishedMain, "") != "upstream/trunk" {
		t.Fatalf("published source: %+v %v", info, err)
	}
	// Both entry points start concurrently. One pins the choice shown in the picker,
	// while a programmatic caller requests the configured upstream by name.
	api := make(chan error, 1)
	go func() {
		_, _, err := r.svc.NewWorktree(context.Background(), r.dir, "api", "published main")
		api <- err
	}()
	start := func(branch, source string) wire.GitWorktreeResult {
		t.Helper()
		result, err := r.svc.WorktreeCreate(r.call, &wire.GitWorktreeCreateParams{
			Repo: r.dir, Path: filepath.Join(r.home, branch), Branch: branch, Source: &source,
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := start("web", "published upstream/trunk")
	if err := <-api; err != nil {
		t.Fatal(err)
	}
	if !result.Success || r.run("rev-parse", "api") != published || r.run("rev-parse", "web") != published {
		t.Fatalf("published worktrees: %+v, %s", result, wire.Val(result.Error, ""))
	}
	if after := snapshot(); after != before {
		t.Fatalf("active checkout changed\nbefore: %s\nafter: %s", before, after)
	}
	if b, err := os.ReadFile(fetchHead); err != nil || string(b) != "another fetch\n" {
		t.Fatalf("FETCH_HEAD changed: %q, %v", b, err)
	}
	r.run("remote", "set-url", "upstream", "../offline.git")
	result = start("offline", "published main")
	if result.Success || !wire.Val(result.FetchFailed, false) || r.run("branch", "--list", "offline") != "" {
		t.Fatalf("offline fetch created a branch: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(r.home, "offline")); !os.IsNotExist(err) {
		t.Fatal("offline fetch left a worktree behind", err)
	}
	if result := start("offline", "main"); !result.Success || r.run("rev-parse", "offline") != local {
		t.Fatalf("explicit local fallback: %+v", result)
	}
}
