//go:build unix

package pi

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func liveModel(t *testing.T) string {
	if os.Getenv("OUTPOST_LIVE_PI") != "1" {
		t.Skip("set OUTPOST_LIVE_PI=1 to use the real Pi CLI")
	}
	return cmp.Or(os.Getenv("OUTPOST_LIVE_PI_MODEL"), "lab/qwen3.6:35b-a3b")
}

// liveTurn runs prompt to its end, answering each request with answer, and returns the
// requests asked and the turn's end.
func liveTurn(t *testing.T, rt session.Runtime, prompt string, answer string) ([]*session.RequestOpen, session.AdapterEvent) {
	t.Helper()
	if err := rt.StartTurn(session.TurnInput{Text: prompt}); err != nil {
		t.Fatal(err)
	}
	var asked []*session.RequestOpen
	timeout := time.After(4 * time.Minute)
	for {
		select {
		case e, open := <-rt.Events():
			if !open || e.Kind == session.EventExit {
				t.Fatalf("Pi exited during the turn: %+v", e)
			}
			if e.Request != nil {
				asked = append(asked, e.Request)
				if err := rt.Answer(e.Request.Key, session.Answer{Decision: answer}); err != nil {
					t.Fatal(err)
				}
			}
			if e.Kind == session.EventTurnEnded {
				return asked, e
			}
		case <-timeout:
			t.Fatal("timed out waiting for the real CLI")
		}
	}
}

// Each mode against a real edit, judged by the file rather than the model's reply. Plan is
// tried with full access, the most permissive mode it must override.
func TestLivePiModes(t *testing.T) {
	model := liveModel(t)
	for _, tc := range []struct {
		name, mode     string
		plan, asked    bool
		answer, result string
	}{
		{"ask-accept", session.ModeAsk, false, true, "accept", "after"},
		{"ask-decline", session.ModeAsk, false, true, "decline", "before"},
		{"accept-edits", session.ModeAcceptEdits, false, false, "", "after"},
		{"auto", session.ModeAuto, false, false, "", "after"},
		{"full-access", session.ModeFullAccess, false, false, "", "after"},
		{"plan", session.ModeFullAccess, true, false, "", "before"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "marker.txt")
			if err := os.WriteFile(path, []byte("before\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			rt := harnesstest.Open(t, &Adapter{Env: os.Environ}, session.Session{Cwd: dir, Mode: tc.mode, Plan: tc.plan, Model: &model})
			if id := harnesstest.Next(t, rt).NativeSessionID; id == nil {
				t.Fatal("missing native session ID")
			}
			prompt := "Read marker.txt with the read tool, then use the edit tool to replace before with after in it. Do not use bash. If a tool is refused, say so and stop."
			asked, end := liveTurn(t, rt, prompt, tc.answer)
			got, err := os.ReadFile(path)
			if err != nil || strings.TrimSpace(string(got)) != tc.result || (len(asked) > 0) != tc.asked || end.Status != session.TurnCompleted {
				t.Fatalf("file %q (%v), asked %d, turn %+v", got, err, len(asked), end)
			}
			for _, r := range asked {
				if r.Kind != "file_change" {
					t.Fatalf("asked about %q", r.Kind)
				}
			}
		})
	}
}

// A shell command in ask mode is asked about as a command, and runs once accepted.
func TestLivePiCommand(t *testing.T) {
	model := liveModel(t)
	dir := t.TempDir()
	rt := harnesstest.Open(t, &Adapter{Env: os.Environ}, session.Session{Cwd: dir, Mode: session.ModeAsk, Model: &model})
	harnesstest.Next(t, rt)
	asked, end := liveTurn(t, rt, "Use the bash tool to run: touch made-by-bash. Then reply done.", "accept")
	if len(asked) == 0 || asked[0].Kind != "command" || !strings.Contains(asked[0].Title, "made-by-bash") || end.Status != session.TurnCompleted {
		t.Fatalf("asked %+v, turn %+v", asked, end)
	}
	if _, err := os.Stat(filepath.Join(dir, "made-by-bash")); err != nil {
		t.Fatal(err)
	}
}

// A conversation resumes under its id, forks under a new one, and the catalog lists the model.
func TestLivePiResume(t *testing.T) {
	model := liveModel(t)
	a := &Adapter{Env: os.Environ}
	list, err := a.Models(t.Context())
	if err != nil || !slices.ContainsFunc(list, func(m catalog.Model) bool { return m.ID == model }) {
		t.Fatalf("models: %v %v", list, err)
	}
	dir := t.TempDir()
	rt := harnesstest.Open(t, a, session.Session{Cwd: dir, Mode: session.ModeAsk, Model: &model})
	id := harnesstest.Next(t, rt).NativeSessionID
	if _, end := liveTurn(t, rt, "Reply with the single word ok.", "decline"); end.Status != session.TurnCompleted {
		t.Fatalf("turn: %+v", end)
	}
	rt.Close()
	<-rt.Done()
	resumed := harnesstest.Open(t, a, session.Session{Cwd: dir, Mode: session.ModeAsk, NativeID: id, RequireResume: true})
	if got := harnesstest.Next(t, resumed).NativeSessionID; got == nil || *got != *id {
		t.Fatal("resume changed identity")
	}
	fork := harnesstest.Open(t, a, session.Session{Cwd: dir, Mode: session.ModeAsk, ForkedFrom: &session.ForkedFrom{NativeID: *id}})
	if got := harnesstest.Next(t, fork).NativeSessionID; got == nil || *got == *id {
		t.Fatal("fork reused its source")
	}
}

// The Compact action is Pi's compact command. A conversation shorter than what Pi keeps is
// refused in Pi's words; which of the two happens depends on Pi's own compaction settings.
func TestLivePiCompact(t *testing.T) {
	model := liveModel(t)
	rt := harnesstest.Open(t, &Adapter{Env: os.Environ}, session.Session{Cwd: t.TempDir(), Mode: session.ModeAsk, Model: &model})
	harnesstest.Next(t, rt)
	if _, end := liveTurn(t, rt, "Write three short sentences about rivers.", "decline"); end.Status != session.TurnCompleted {
		t.Fatalf("turn: %+v", end)
	}
	_, end := liveTurn(t, rt, "/compact", "decline")
	refused := end.Status == session.TurnFailed && end.Failure != nil && strings.Contains(end.Failure.Message, "Nothing to compact")
	if end.Status != session.TurnCompleted && !refused {
		t.Fatalf("compaction: %+v %+v", end, end.Failure)
	}
	t.Logf("compaction: %s", end.Status)
	if _, end := liveTurn(t, rt, "Reply with the single word ok.", "decline"); end.Status != session.TurnCompleted {
		t.Fatalf("the turn after: %+v", end)
	}
}
