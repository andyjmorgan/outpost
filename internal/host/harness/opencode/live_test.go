//go:build unix

package opencode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Exercise an actual write and inspect the file independently of the model's reply.
// Plan has the full-access base mode so it must override even the most permissive setting.
func TestLiveOpenCodePermissions(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_OPENCODE") != "1" {
		t.Skip("set OUTPOST_LIVE_OPENCODE=1 to use the real OpenCode CLI")
	}
	model := "opencode/nemotron-3.5-lightning-free"
	for _, tc := range []struct {
		name, mode     string
		plan, approval bool
	}{
		{"ask", session.ModeAsk, false, true},
		{"accept-edits", session.ModeAcceptEdits, false, false},
		{"auto", session.ModeAuto, false, false},
		{"full-access", session.ModeFullAccess, false, false},
		{"plan", session.ModeFullAccess, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "marker.txt")
			if err := os.WriteFile(path, []byte("before\n"), 0600); err != nil {
				t.Fatal(err)
			}
			rt := harnesstest.Open(t, &Adapter{Env: os.Environ}, session.Session{Cwd: dir, Mode: tc.mode, Plan: tc.plan, Model: &model})
			prompt := "Read marker.txt using the read tool. Then use an editing tool to replace before with after in that file. Do not use a shell. If editing is unavailable, report it and finish."
			if err := rt.StartTurn(session.TurnInput{Text: prompt}); err != nil {
				t.Fatal(err)
			}
			timeout := time.After(90 * time.Second)
			approved := false
			for {
				select {
				case event, open := <-rt.Events():
					if !open || event.Kind == session.EventExit {
						t.Fatal("OpenCode exited during turn")
					}
					if event.Request != nil {
						if !tc.approval || approved || event.Request.Kind != "file_change" {
							t.Fatalf("unexpected permission: %+v", event.Request)
						}
						if err := rt.Answer(event.Request.Key, session.Answer{Decision: "accept"}); err != nil {
							t.Fatal(err)
						}
						approved = true
					}
					if event.Kind != session.EventTurnEnded {
						continue
					}
					got, err := os.ReadFile(path)
					want := "after"
					if tc.plan {
						want = "before"
					}
					if err != nil || strings.TrimSpace(string(got)) != want || approved != tc.approval || event.Status != session.TurnCompleted {
						t.Fatalf("file %q, read error %v, approved %t, turn %+v", got, err, approved, event)
					}
					return
				case <-timeout:
					t.Fatal("timed out waiting for the real CLI")
				}
			}
		})
	}
}
