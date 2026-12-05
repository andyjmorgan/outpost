//go:build unix

// They compare git's output byte for byte, which Git for Windows changes (line endings, paths).

package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session started from GitHub clones the repository into the machine's own folder once,
// fetches the chosen branch every time and makes its worktree on a new branch off it. The
// token comes from Outpost for each preparation and is never written into the clone.
func TestPrepareGitHub(t *testing.T) {
	r := newRepo(t)
	gh := filepath.Join(r.home, "gh")
	remote := filepath.Join(gh, "acme", "widget.git")
	r.git(r.home, "init", "-q", "--bare", "-b", "main", remote)
	r.write("a.txt", "one\n")
	r.commit("first")
	r.run("push", "-q", remote, "main")
	r.run("switch", "-q", "-c", "feature")
	r.write("b.txt", "two\n")
	feature := r.commit("feature work")
	r.run("push", "-q", remote, "feature")

	asked := 0
	r.svc.GitHubBase = "file://" + gh
	r.svc.GitHubToken = func(_ context.Context, repo string) (string, error) {
		asked++
		if repo != "acme/widget" {
			t.Errorf("token asked for %q", repo)
		}
		return "secret-token", nil
	}
	var phases []string
	report := func(p Progress) error {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
		return nil
	}
	ctx := context.Background()
	clone, path, err := r.svc.PrepareGitHub(ctx, "acme/widget", "feature", "claude/one", "prep_1", report)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(r.home, GitHubReposDir, "acme", "widget"); !strings.HasSuffix(clone, want[len(r.home):]) {
		t.Fatalf("cloned into %s", clone)
	}
	if path != filepath.Join(clone, WorktreesDir, "one") {
		t.Fatalf("worktree at %s", path)
	}
	if got := r.git(path, "rev-parse", "HEAD"); got != feature {
		t.Fatalf("the worktree is at %s, not the feature branch's %s", got, feature)
	}
	if got := r.git(path, "rev-parse", "--abbrev-ref", "HEAD"); got != "claude/one" {
		t.Fatalf("the worktree is on %q", got)
	}
	if !strings.Contains(strings.Join(phases, " "), "clone") {
		t.Fatalf("phases %v", phases)
	}
	config, _ := os.ReadFile(filepath.Join(clone, ".git", "config"))
	if strings.Contains(string(config), "secret-token") || strings.Contains(string(config), "extraHeader") {
		t.Fatalf("the clone's config holds the token:\n%s", config)
	}

	// A new commit upstream: the next session fetches it into the same clone.
	r.write("c.txt", "three\n")
	next := r.commit("more")
	r.run("push", "-q", remote, "feature")
	phases = nil
	_, second, err := r.svc.PrepareGitHub(ctx, "acme/widget", "feature", "claude/two", "prep_2", report)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.git(second, "rev-parse", "HEAD"); got != next {
		t.Fatalf("the second worktree is at %s, not %s", got, next)
	}
	if strings.Contains(strings.Join(phases, " "), "clone") {
		t.Fatalf("cloned again: %v", phases)
	}
	if asked != 2 {
		t.Fatalf("token asked %d times", asked)
	}

	// The host stopped after publishing the second worktree; the branch moves on before the
	// retry, which still resumes the worktree it made rather than refusing it.
	r.write("d.txt", "four\n")
	r.commit("later")
	r.run("push", "-q", remote, "feature")
	if _, again, err := r.svc.PrepareGitHub(ctx, "acme/widget", "feature", "claude/two", "prep_2", report); err != nil || again != second {
		t.Fatalf("resuming a published worktree: %s %v", again, err)
	}
	// Asking that preparation to start from another branch does not resume the old worktree.
	if _, _, err := r.svc.PrepareGitHub(ctx, "acme/widget", "main", "claude/two", "prep_2", report); err == nil {
		t.Fatal("resumed a worktree made from another branch")
	}
	if _, again, err := r.svc.PrepareGitHub(ctx, "acme/widget", "main", "claude/two", "prep_2", report); err == nil {
		t.Fatalf("a second retry from main resumed %s", again)
	}
	if _, again, err := r.svc.PrepareGitHub(ctx, "acme/widget", "feature", "claude/two", "prep_2", report); err != nil || again != second {
		t.Fatalf("resuming from the original branch after a refused retry: %s %v", again, err)
	}
	if !ValidGitHubRepo("acme/.github") || ValidGitHubRepo("acme/.GIT") || ValidGitHubRepo("acme/..") {
		t.Fatal("dot names")
	}

	for name, try := range map[string][2]string{
		"a missing branch":     {"acme/widget", "nope"},
		"a branch like option": {"acme/widget", "-x"},
		"a path-like repo":     {"acme/../etc", "main"},
		"a dot repo":           {"acme/.git", "main"},
	} {
		if _, _, err := r.svc.PrepareGitHub(ctx, try[0], try[1], "claude/x-"+strings.ReplaceAll(name, " ", "-"), "prep_x", report); err == nil {
			t.Errorf("%s: prepared", name)
		}
	}

	// Without the sign-in, nothing is cloned.
	r.svc.GitHubToken = func(context.Context, string) (string, error) { return "", errors.New("not connected") }
	if _, _, err := r.svc.PrepareGitHub(ctx, "acme/other", "main", "claude/three", "prep_3", report); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("without a token: %v", err)
	}
	if _, err := os.Stat(r.svc.GitHubFolder("acme/other")); !os.IsNotExist(err) {
		t.Fatalf("a clone was left: %v", err)
	}
}

// Another folder at the clone's place is never taken for Outpost's clone.
func TestPrepareGitHubRefusesAForeignFolder(t *testing.T) {
	r := newRepo(t)
	r.svc.GitHubBase = "file://" + filepath.Join(r.home, "gh")
	r.svc.GitHubToken = func(context.Context, string) (string, error) { return "t", nil }
	dir := r.svc.GitHubFolder("acme/widget")
	r.git(r.home, "init", "-q", dir)
	if _, _, err := r.svc.PrepareGitHub(context.Background(), "acme/widget", "main", "claude/x", "prep_1", func(Progress) error { return nil }); err == nil || !strings.Contains(err.Error(), "not Outpost's clone") {
		t.Fatalf("got %v", err)
	}
}
