//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestRepositoryTagsAcrossCheckouts(t *testing.T) {
	r := newRig(t, false)
	r.svc.Repository = func(_ context.Context, dir string) *wire.SessionRepository {
		switch dir {
		case "/work":
			return &wire.SessionRepository{Root: ptr(dir), Github: ptr("org/first")}
		case "/other", "/other/worktree":
			return &wire.SessionRepository{Root: ptr("/other"), Github: ptr("org/second")}
		case "/third":
			return &wire.SessionRepository{Root: ptr(dir), Github: ptr("org/third")}
		}
		return nil
	}
	sub, _, _, err := r.svc.Watch(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	id := r.start("edit")
	rt := r.untilCalls(1)
	for _, edit := range []struct{ path, status string }{
		{"/third/no", ItemFailed}, {"/other/deleted", ItemCompleted}, {"/other/worktree/again", ItemCompleted},
	} {
		item := ItemUpdate{Key: edit.path, Type: "file_change", Status: edit.status,
			Body: body(map[string]any{"changes": []any{map[string]string{"path": edit.path}}})}
		if err := r.svc.apply(r.ctx, id, rt, AdapterEvent{Kind: EventItem, Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.svc.apply(r.ctx, id, rt, AdapterEvent{Kind: EventRepository, RepositoryDir: "/third"}); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"org/remote-only", "Org/REMOTE-only", "bad/repo/path"} {
		if err := r.svc.apply(r.ctx, id, rt, AdapterEvent{Kind: EventRepository, GitHubRepository: slug}); err != nil {
			t.Fatal(err)
		}
	}
	session, err := r.store.Session(r.ctx, id)
	want := []string{"org/first", "org/second", "org/third", "org/remote-only"}
	if err != nil || !slices.Equal(wire.GitHubRepositories(session.Wire().Repositories), want) {
		t.Fatalf("snapshot: %+v, %v", session, err)
	}
	var updates []string
	for len(sub.C) > 0 {
		ev := <-sub.C
		if ev.Type == EventSessionTagsChanged && ev.SessionID == id {
			updates = append(updates, string(ev.Entity))
		}
	}
	if len(updates) != len(want) {
		t.Fatalf("tag updates: %v", updates)
	}
	for i, got := range updates {
		data, _ := json.Marshal(map[string][]string{"githubRepositories": want[:i+1], "pullRequests": {}})
		if got != string(data) {
			t.Errorf("update %d: %s, want %s", i, got, data)
		}
	}
}
