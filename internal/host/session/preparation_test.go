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
