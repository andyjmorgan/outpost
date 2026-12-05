//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"slices"
	"testing"
	"time"
)

// The New session dialog's recent folders come from the machine: the folders sessions worked
// in, newest first, each once. They used to come from the legacy list, which sessions started
// through session.start never enter, so the strip was always empty.
func TestRecentFoldersComeFromTheSessions(t *testing.T) {
	r := newRig(t, false)
	start := func(cwd string, git map[string]any) {
		t.Helper()
		r.must(r.cmd("", "session.start", map[string]any{"sessionId": newID("ses"), "harness": "fake", "cwd": cwd, "mode": ModeAsk, "git": git}))
		time.Sleep(5 * time.Millisecond) // distinct times, so the order is the order started
	}
	paths := func(limit int) []string {
		t.Helper()
		got, err := r.svc.Folders(r.ctx, limit)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, f := range got {
			out = append(out, f.Path)
		}
		return out
	}
	if got := paths(0); len(got) != 0 {
		t.Fatalf("no sessions yet: %v", got)
	}
	if _, err := r.svc.SaveAgent(r.ctx, newID("ses"), "/home/u", AgentSettings{Name: "Navi", Job: "Check", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	start("/a", nil)
	start("/b", nil)
	start("/repo/.claude/worktrees/fix", map[string]any{"repo": "/repo", "branch": "fix", "worktree": "/repo/.claude/worktrees/fix"})
	start("/a", nil)
	r.svc.MoreFolders = func() []FolderUse {
		return []FolderUse{{Path: "/old", LastUsed: time.Now().Add(-time.Hour)}, {Path: "/b", LastUsed: time.Now().Add(-time.Hour)}, {Path: "", LastUsed: time.Now()}}
	}
	if got, want := paths(0), []string{"/a", "/repo", "/b", "/old"}; !slices.Equal(got, want) {
		t.Fatalf("recent folders: %v, want %v (newest first, once each, a worktree as its repository, no named agent's home)", got, want)
	}
	if got := paths(2); !slices.Equal(got, []string{"/a", "/repo"}) {
		t.Fatalf("limited to two: %v", got)
	}
}
