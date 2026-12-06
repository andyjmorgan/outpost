package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func commandItem(key, status string, exitCode *int) session.AdapterEvent {
	body, _ := json.Marshal(map[string]any{"command": "npm run dev", "exitCode": exitCode})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: "command", Status: status, Body: body}}
}

func ends(events []session.AdapterEvent) (out string, end *session.TaskEnd) {
	for _, e := range events {
		switch e.Kind {
		case session.EventTaskOutput:
			out += e.TaskOutput.Text
		case session.EventTaskEnded:
			end = e.TaskEnd
		}
	}
	return out, end
}

// A background terminal's output is passed on as it grows, and its end only on Codex's word:
// a command item that completes without an exit code may only have handed its terminal back.
func TestBackgroundTerminalOutputAndEnd(t *testing.T) {
	rt := &runtime{tr: NewTranslator(), terminalOf: map[string]string{"item-1": "p1", "item-2": "p2"}}
	rt.tr.builder("item-1").WriteString("ready\n")
	if out := rt.terminalOutput("p1", "item-1", false); out == nil || out.TaskOutput.Text != "ready\n" || out.TaskOutput.Skipped {
		t.Fatalf("first output: %+v", out)
	}
	if out := rt.terminalOutput("p1", "item-1", false); out != nil {
		t.Fatalf("nothing new was printed: %+v", out.TaskOutput)
	}
	rt.tr.builder("item-1").WriteString("hmr update\n")

	if got := rt.terminalEnded(commandItem("item-1", session.ItemCompleted, nil)); got != nil {
		t.Fatalf("a completion without an exit code ended it: %+v", got)
	}
	code := 2
	out, end := ends(rt.terminalEnded(commandItem("item-1", session.ItemFailed, &code)))
	if out != "hmr update\n" || end == nil || end.ID != "p1" || end.Key != "item-1" || end.Status != session.TaskFailed || *end.ExitCode != 2 {
		t.Fatalf("the end: %q %+v", out, end)
	}
	if again := rt.terminalEnded(commandItem("item-1", session.ItemFailed, &code)); again != nil {
		t.Fatalf("ended twice: %+v", again)
	}
	if got := rt.terminalEnded(commandItem("not-a-terminal", session.ItemFailed, &code)); got != nil {
		t.Fatalf("a foreground command is not a task: %+v", got)
	}

	// A completed item carries all of its output, also what was never streamed (Codex returns
	// a command's first output to the agent when it hands the terminal back): it replaces
	// what was kept, and says when Codex cut it.
	rt.terminalOf["item-3"] = "p3"
	rt.tr.builder("item-3").WriteString("line 2\n")
	rt.terminalOutput("p3", "item-3", false)
	full, _ := json.Marshal(map[string]any{"exitCode": 3, "output": "line 1\nline 2\nerr\n", "outputTruncated": false})
	var final *session.TaskOutput
	for _, e := range rt.terminalEnded(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "item-3", Type: "command", Status: session.ItemFailed, Body: full}}) {
		if e.Kind == session.EventTaskOutput {
			final = e.TaskOutput
		}
	}
	if final == nil || !final.Replace || final.Skipped || final.Text != "line 1\nline 2\nerr\n" {
		t.Fatalf("final output: %+v", final)
	}

	// Asked to stop: stopped, whatever code the kill left.
	rt.stopping = map[string]bool{"p2": true}
	killed := 143
	if _, end := ends(rt.terminalEnded(commandItem("item-2", session.ItemFailed, &killed))); end == nil || end.Status != session.TaskStopped || *end.ExitCode != 143 {
		t.Fatalf("a stopped terminal: %+v", end)
	}
}

// Only the end of a long output is passed on, and it says what it left out.
func TestBackgroundTerminalOutputIsBounded(t *testing.T) {
	rt := &runtime{tr: NewTranslator()}
	rt.tr.builder("i").WriteString(strings.Repeat("x\n", session.TaskOutputKeep))
	out := rt.terminalOutput("p", "i", false)
	if out == nil || !out.TaskOutput.Skipped || len(out.TaskOutput.Text) != session.TaskOutputKeep {
		t.Fatalf("a long output: skipped %v, %d bytes", out != nil && out.TaskOutput.Skipped, len(out.TaskOutput.Text))
	}
}

// Through the stand-in app-server: a terminal it lists is running with what it runs and where,
// and stopping it records that it was stopped, not that it finished.
func TestStoppingABackgroundTerminalThroughTheAppServer(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_codex_terminal"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "mode": session.ModeAuto, "prompt": "Review the agent cards", "messageId": "msg-1"})
	s := r.until(id, "the terminal to be listed", func(s *session.Session) bool { return len(s.BackgroundTasks) == 1 })
	task := s.BackgroundTasks[0]
	if task.ID != "test-terminal" || task.Command != "go test ./..." || task.Cwd == "" || !task.CanStop || task.Status != session.TaskRunning {
		t.Fatalf("listed terminal: %+v", task)
	}
	r.cmd(id, "task.stop", map[string]any{"taskId": "test-terminal"})
	s = r.until(id, "the terminal to be stopped", func(s *session.Session) bool { return len(s.BackgroundTasks) == 0 && len(s.RecentTasks) == 1 })
	if got := s.RecentTasks[0]; got.ID != "test-terminal" || got.Status != session.TaskStopped || got.ExitCode != nil || got.EndedAt == nil {
		t.Fatalf("stopped terminal: %+v", got)
	}
	if stops := r.sent("thread/backgroundTerminals/terminate"); len(stops) != 1 || stops[0]["processId"] != "test-terminal" {
		t.Fatalf("terminate calls: %v", stops)
	}
}
