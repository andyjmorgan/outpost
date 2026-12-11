//go:build unix

package pi

import (
	"bufio"
	"cmp"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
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

// A conversation the real CLI had on its own, in a profile of its own (the models of the one
// PI_CODING_AGENT_DIR names, and nothing else), is listed with its name, read, resumed in its
// folder with a follow-up, and forked from another folder.
func TestLivePiImport(t *testing.T) {
	model := liveModel(t)
	agentDir := t.TempDir()
	from := cmp.Or(os.Getenv("PI_CODING_AGENT_DIR"), filepath.Join(os.Getenv("HOME"), ".pi", "agent"))
	models, err := os.ReadFile(filepath.Join(from, "models.json"))
	if err != nil {
		t.Skipf("no models.json to copy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), models, 0o600); err != nil {
		t.Fatal(err)
	}
	env := hostenv.Merge(os.Environ(), map[string]*string{"PI_CODING_AGENT_DIR": &agentDir, "PI_SKIP_VERSION_CHECK": ptr("1"), "PI_CODING_AGENT_SESSION_DIR": nil})
	work := t.TempDir()

	// The person's own Pi, outside Outpost.
	cmd := exec.Command("pi", "--mode", "rpc", "--model", model, "--name", "Live import")
	cmd.Dir, cmd.Env = work, env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(stdin, `{"id":"p","type":"prompt","message":"Reply with the single word APPLE."}`+"\n"); err != nil {
		t.Fatal(err)
	}
	settled := make(chan error, 1)
	go func() {
		scan := bufio.NewScanner(stdout)
		scan.Buffer(make([]byte, 1<<20), 64<<20)
		for scan.Scan() {
			if strings.Contains(scan.Text(), `"type":"agent_settled"`) {
				settled <- nil
				io.Copy(io.Discard, stdout)
				return
			}
		}
		settled <- errors.New("Pi exited before the prompt settled")
	}()
	select {
	case err := <-settled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Minute):
		cmd.Process.Kill()
		t.Fatal("timed out waiting for the real CLI")
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("pi: %v", err)
	}

	a := &Adapter{Env: func() []string { return env }}
	var found *session.Importable
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(time.Second) {
		list, err := a.Importable(t.Context(), session.ImportQuery{Search: "live import"})
		if err != nil {
			t.Fatal(err)
		}
		// Just written counts as open for a few seconds.
		if len(list) == 1 && !list[0].Live {
			found = &list[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("listed: %+v", list)
		}
	}
	if found.Title != "Live import" || found.Model != "" || filepath.Clean(found.Cwd) != filepath.Clean(work) {
		t.Fatalf("found: %+v", found)
	}
	msgs, err := a.ImportHistory(t.Context(), *found, 200)
	if err != nil || len(msgs) != 2 || msgs[0].Text != "Reply with the single word APPLE." || !strings.Contains(strings.ToUpper(msgs[1].Text), "APPLE") {
		t.Fatalf("history: %+v %v", msgs, err)
	}

	// Imported: resumed under its id in its folder, with a follow-up. No model is named, and
	// Pi restores the conversation's own.
	rt := harnesstest.Open(t, a, session.Session{Cwd: found.Cwd, Mode: session.ModeAsk, NativeID: &found.NativeID, RequireResume: true})
	opened := harnesstest.Next(t, rt)
	if got := opened.NativeSessionID; got == nil || *got != found.NativeID {
		t.Fatalf("resumed %v, want %s", got, found.NativeID)
	}
	if opened.Model == nil || *opened.Model != model {
		t.Fatalf("resumed with model %v, want %s", opened.Model, model)
	}
	if _, end := liveTurn(t, rt, "Which word did you reply with? Reply with that word only.", "decline"); end.Status != session.TurnCompleted {
		t.Fatalf("follow-up: %+v", end)
	}
	rt.Close()
	<-rt.Done()
	msgs, err = a.ImportHistory(t.Context(), *found, 200)
	if err != nil || len(msgs) != 4 || !strings.Contains(strings.ToUpper(msgs[3].Text), "APPLE") {
		t.Fatalf("history after: %+v %v", msgs, err)
	}

	// Forked from another folder: a copy there, the original left as it was.
	elsewhere := t.TempDir()
	fork := harnesstest.Open(t, a, session.Session{Cwd: elsewhere, Mode: session.ModeAsk, ForkedFrom: &session.ForkedFrom{NativeID: found.NativeID}, Model: &model})
	copied := harnesstest.Next(t, fork).NativeSessionID
	if copied == nil || *copied == found.NativeID {
		t.Fatal("fork reused its source")
	}
	fork.Close()
	<-fork.Done()
	if one, err := a.ImportLookup(t.Context(), *copied); err != nil || one == nil || filepath.Clean(one.Cwd) != filepath.Clean(elsewhere) {
		t.Fatalf("fork: %+v %v", one, err)
	}

	// Kept under a name and a folder of the person's own: Pi would ask at the terminal before
	// opening it by id, so it is opened by its file.
	kept, _, _ := a.find(found.NativeID, found.Cwd)
	shared := filepath.Join(agentDir, "sessions", "shared", "notes.jsonl")
	if err := os.MkdirAll(filepath.Dir(shared), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, shared); err != nil {
		t.Fatal(err)
	}
	if one, err := a.ImportLookup(t.Context(), found.NativeID); err != nil || one == nil || one.Title != "Live import" {
		t.Fatalf("kept elsewhere: %+v %v", one, err)
	}
	rt = harnesstest.Open(t, a, session.Session{Cwd: found.Cwd, Mode: session.ModeAsk, NativeID: &found.NativeID, RequireResume: true})
	if got := harnesstest.Next(t, rt).NativeSessionID; got == nil || *got != found.NativeID {
		t.Fatalf("resumed %v, want %s", got, found.NativeID)
	}
	if _, end := liveTurn(t, rt, "Reply with the single word PEAR.", "decline"); end.Status != session.TurnCompleted {
		t.Fatalf("follow-up in the kept file: %+v", end)
	}
	rt.Close()
	<-rt.Done()
	if msgs, err = a.ImportHistory(t.Context(), *found, 200); err != nil || len(msgs) != 6 || !strings.Contains(strings.ToUpper(msgs[5].Text), "PEAR") {
		t.Fatalf("history of the kept file: %+v %v", msgs, err)
	}
}

func ptr(s string) *string { return &s }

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
