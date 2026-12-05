//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"errors"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
)

func TestPreparationOutlivesCallerAndRetriesOnlyOnce(t *testing.T) {
	r := newRig(t, false)
	release := make(chan struct{})
	r.svc.Prepare = func(ctx context.Context, folder, branch, from, key string, report func(gitops.Progress) error) (string, string, error) {
		if err := report(gitops.Progress{Phase: "fetch"}); err != nil {
			return "", "", err
		}
		if from == "published main" {
			return "", "", errors.New("remote unavailable")
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-release:
		}
		if err := report(gitops.Progress{Phase: "finalizing"}); err != nil {
			return "", "", err
		}
		return folder, folder + "/" + branch, nil
	}
	cmd := Command{ID: "start", Op: "session.start", SessionID: "s", Args: body(map[string]any{"harness": "fake", "cwd": "/repo", "mode": "ask", "prompt": "original", "images": []string{"/tmp/attachment"}, "worktree": map[string]any{"branch": "topic", "from": "published main", "background": true}})}
	client, disconnect := context.WithCancel(r.ctx)
	seq := r.must(r.svc.Execute(client, cmd))
	disconnect()
	if got := r.must(r.svc.Execute(r.ctx, cmd)); got != seq {
		t.Fatalf("replayed receipt = %d, want %d", got, seq)
	}
	failed := r.until("s", "fetch failure", func(s *Session) bool { return s.Preparation != nil && s.Preparation.FetchFailed })
	if failed.Title != nil {
		t.Fatal("exposed first-prompt draft as a session title")
	}
	if r.fake.last() != nil {
		t.Fatal("agent started on a failed fetch")
	}
	d, err := r.svc.setupDraft(r.ctx, "s")
	if err != nil || d.Text != "original" || len(d.Images) != 1 {
		t.Fatalf("draft %+v, %v", d, err)
	}
	retry := Command{ID: "retry", SessionID: "s", Op: "worktree.retry", Args: body(map[string]string{"attempt": failed.Preparation.Attempt, "from": "main", "text": "edited"})}
	if _, err := r.svc.ExecuteAs(r.ctx, retry, Allowed{}); code(err) != "forbidden" {
		t.Fatalf("retried a draft with an image without files scope: %v", err)
	}
	seq = r.must(r.svc.Execute(r.ctx, retry))
	if got := r.must(r.svc.Execute(r.ctx, retry)); got != seq {
		t.Fatal("retry receipt changed")
	}
	_, err = r.cmd("s", "worktree.cancel", map[string]string{"attempt": failed.Preparation.Attempt})
	if code(err) != "conflict" {
		t.Fatalf("stale cancel: %v", err)
	}
	close(release)
	rt := r.untilCalls(1)
	if rt.session.Cwd != "/repo/topic" || rt.Calls()[0] != "start:edited" {
		t.Fatalf("agent started in %s with %v", rt.session.Cwd, rt.Calls())
	}
	if _, err = r.svc.setupDraft(r.ctx, "s"); code(err) != "not_found" {
		t.Fatalf("draft after start: %v", err)
	}
	turns, items, err := r.store.MaxOrdinals(r.ctx, "s")
	if err != nil || turns != 1 || items != 1 {
		t.Fatalf("created %d turns, %d items: %v", turns, items, err)
	}
}

func TestInterruptedPreparationRecoversAsDraft(t *testing.T) {
	r := newRig(t, false)
	s := &Session{ID: "s", Status: StatusStarting, Cwd: "/repo", Preparation: &Preparation{Key: "prep_abc", Branch: "topic", Progress: gitops.Progress{Phase: "checkout"}}}
	_, err := r.svc.commit(r.ctx, Write{Changes: []any{s}, Draft: &worktreeDraft{SessionID: "s", Text: "saved"}})
	if err != nil {
		t.Fatal(err)
	}
	cleaned := false
	r.svc.DiscardPreparation = func(ctx context.Context, folder, branch, key string) error {
		cleaned = folder == "/repo" && branch == "topic" && key == "prep_abc"
		return nil
	}
	if err := r.svc.recoverSession(r.ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	d, err := r.svc.setupDraft(r.ctx, "s")
	if err != nil || d.Text != "saved" || !cleaned || !s.Preparation.stopped() || r.fake.last() != nil {
		t.Fatalf("recovered %+v, draft %+v, clean %t, %v", s, d, cleaned, err)
	}
}

// A session started from GitHub works in the machine's own clone, whatever cwd the client sent;
// the preparation remembers the repository, so a retry and a restart go back to GitHub.
func TestPreparationFromGitHub(t *testing.T) {
	r := newRig(t, false)
	r.svc.Prepare = func(context.Context, string, string, string, string, func(gitops.Progress) error) (string, string, error) {
		t.Error("prepared from a folder")
		return "", "", errors.New("no")
	}
	r.svc.GitHubFolder = func(repo string) string { return "/home/u/outpost/repos/" + repo }
	var asked []string
	r.svc.PrepareGitHub = func(ctx context.Context, repo, base, branch, key string, report func(gitops.Progress) error) (string, string, error) {
		asked = append(asked, repo+"@"+base+"->"+branch)
		if err := report(gitops.Progress{Phase: "clone"}); err != nil {
			return "", "", err
		}
		if len(asked) == 1 {
			return "", "", errors.New("GitHub refused the sign-in")
		}
		dir := "/home/u/outpost/repos/" + repo
		return dir, dir + "/.claude/worktrees/" + branch, nil
	}
	start := func(id string, worktree map[string]any) error {
		_, err := r.svc.Execute(r.ctx, Command{ID: id, Op: "session.start", SessionID: id, Args: body(map[string]any{"harness": "fake", "cwd": "/elsewhere", "mode": "ask", "prompt": "go", "worktree": worktree})})
		return err
	}
	if err := start("fg", map[string]any{"branch": "topic", "from": "main", "github": "acme/widget"}); code(err) != "invalid" {
		t.Fatalf("a GitHub start not in the background: %v", err)
	}
	if err := start("bad", map[string]any{"branch": "topic", "from": "main", "background": true, "github": "../etc"}); code(err) != "invalid" {
		t.Fatalf("a bad repository: %v", err)
	}
	if err := start("s", map[string]any{"branch": "topic", "from": "dev", "background": true, "github": "acme/widget"}); err != nil {
		t.Fatal(err)
	}
	failed := r.until("s", "clone failure", func(s *Session) bool { return s.Preparation != nil && s.Preparation.Phase == "failed" })
	if failed.Cwd != "/home/u/outpost/repos/acme/widget" || failed.Preparation.GitHub != "acme/widget" || !failed.Preparation.FetchFailed {
		t.Fatalf("failed preparation: cwd %s, %+v", failed.Cwd, failed.Preparation)
	}
	r.must(r.svc.Execute(r.ctx, Command{ID: "retry", SessionID: "s", Op: "worktree.retry", Args: body(map[string]string{"attempt": failed.Preparation.Attempt})}))
	rt := r.untilCalls(1)
	if rt.session.Cwd != "/home/u/outpost/repos/acme/widget/.claude/worktrees/topic" {
		t.Fatalf("agent started in %s", rt.session.Cwd)
	}
	if len(asked) != 2 || asked[1] != "acme/widget@dev->topic" {
		t.Fatalf("asked %v", asked)
	}
}
