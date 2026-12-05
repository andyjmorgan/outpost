//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A session in a folder that is not there used to be created and then fail at once. The
// machine now says so when asked to start it, and nothing is recorded.
func TestASessionNeedsAFolderThatIsThere(t *testing.T) {
	r := newRig(t, false)
	home := t.TempDir()
	state := filepath.Join(home, ".outpost")
	work := filepath.Join(home, "work")
	file := filepath.Join(home, "notes.txt")
	for _, d := range []string{state, work} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := fence.New(home).Protect(state)
	r.svc.Folder = FolderCheck(&f)
	prepared := false
	r.svc.Prepare = func(context.Context, string, string, string, string, func(gitops.Progress) error) (string, string, error) {
		prepared = true
		return "", "", errors.New("not reached")
	}
	worktreeMade := false
	r.svc.Worktree = func(context.Context, string, string, string) (string, string, error) {
		worktreeMade = true
		return "", "", errors.New("not reached")
	}
	missing := filepath.Join(home, "nope")
	for _, c := range []struct {
		name, cwd, code, reason string
		worktree                map[string]any
	}{
		{"a folder that does not exist", missing, "invalid", "folderMissing", nil},
		{"a file", file, "invalid", "notAFolder", nil},
		{"the agent's own state", state, "forbidden", "protected", nil},
		{"a worktree of a repository that is not there", missing, "invalid", "folderMissing", map[string]any{"branch": "b"}},
		{"a background worktree of a repository that is not there", missing, "invalid", "folderMissing", map[string]any{"branch": "b", "background": true}},
	} {
		id := newID("ses")
		_, err := r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": c.cwd, "mode": ModeAsk, "prompt": "hi", "worktree": c.worktree})
		var e *Error
		if !errors.As(err, &e) || e.Code != c.code || e.Reason != c.reason {
			t.Fatalf("%s: %v", c.name, err)
		}
		var we *wire.Error
		if !errors.As(WireError(err), &we) || we.Data.(map[string]any)["reason"] != c.reason {
			t.Fatalf("%s: the client is not told why: %+v", c.name, WireError(err))
		}
		if s, _ := r.store.Session(r.ctx, id); s != nil {
			t.Fatalf("%s: a session was recorded", c.name)
		}
	}
	if prepared || worktreeMade || r.fake.last() != nil {
		t.Fatal("a refused start reached git or the agent")
	}
	// A folder that is there, written untidily, is taken and kept tidy.
	id := newID("ses")
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": work + "/./", "mode": ModeAsk}))
	if s, _ := r.store.Session(r.ctx, id); s == nil || s.Cwd != work {
		t.Fatalf("a session in a folder that is there: %+v", s)
	}
}
