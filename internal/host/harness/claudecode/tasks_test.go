package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// The list of background tasks says what each one is doing: where its card is, when it began,
// a sub-agent's tally of tools, and the file a command writes to.
func TestBackgroundTasksSayWhatTheyAreDoing(t *testing.T) {
	tr := NewTranslator()
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_b","name":"Bash","input":{"command":"npm test","run_in_background":true}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"toolu_b","description":"npm test","task_type":"local_bash","is_backgrounded":true}`))
	tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b","content":"Command running in background with ID: b1. Output is being written to: /tmp/x/tasks/b1.output. You will be notified when it completes."}]}}`))
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"description":"Find callers","subagent_type":"Explore","prompt":"p","run_in_background":true}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash","description":"npm test"},{"task_id":"a1","task_type":"local_agent","description":"Find callers"}]}`))
	linked := tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"toolu_a","description":"Find callers","task_type":"local_agent"}`))
	if len(linked.Events) != 2 || len(linked.Events[1].Tasks) != 2 || linked.Events[1].Tasks[1].Key != "tool:toolu_a" {
		t.Fatalf("the agent should be linked to its card before any progress: %+v", linked.Events)
	}
	res := tr.Line([]byte(`{"type":"system","subtype":"task_progress","task_id":"a1","tool_use_id":"toolu_a","description":"Find callers","usage":{"total_tokens":100,"tool_uses":9,"duration_ms":4000},"last_tool_name":"Grep"}`))
	var tasks []session.BackgroundTask
	for _, e := range res.Events {
		if e.Kind == session.EventTasks {
			tasks = e.Tasks
		}
	}
	if len(tasks) != 2 {
		t.Fatalf("progress did not update the list: %+v", res.Events)
	}
	b, a := tasks[0], tasks[1]
	if b.Key != "tool:toolu_b" || b.OutputFile != "/tmp/x/tasks/b1.output" || b.StartedAt == nil || b.Kind != "command" {
		t.Fatalf("the command: %+v", b)
	}
	if a.Key != "tool:toolu_a" || a.AgentType != "Explore" || a.Tools != 9 || a.LastTool != "Grep" || a.Kind != "subagent" {
		t.Fatalf("the sub-agent: %+v", a)
	}
	if !tr.SetOutput("b1", "✓ 12 passed") || tr.SetOutput("b1", "✓ 12 passed") || tr.Tasks()[0].Output != "✓ 12 passed" {
		t.Fatalf("output: %+v", tr.Tasks()[0])
	}
	if files := tr.OutputFiles(); len(files) != 1 || files["b1"] == "" {
		t.Fatalf("files: %v", files)
	}
	tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"b1","tool_use_id":"toolu_b","status":"completed","summary":"done"}`))
	if got := tr.Tasks(); len(got) != 1 || got[0].ID != "a1" || len(tr.OutputFiles()) != 0 {
		t.Fatalf("after the command ended: %+v", got)
	}
}

// A command's latest line is what a terminal would show: colours gone, redraws resolved.
func TestLastLineOfOutput(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b1.output")
	_ = os.WriteFile(p, []byte("first\n\x1b[32mstream line 4\x1b[0m\nprogress 50%\rprogress 100%\n\n"), 0o600)
	if got := lastLine(p); got != "progress 100%" {
		t.Fatalf("got %q", got)
	}
	if got := lastLine(filepath.Join(t.TempDir(), "none")); got != "" {
		t.Fatalf("missing file: %q", got)
	}
}

func TestResumedTaskPreservesToolAndTurnTotals(t *testing.T) {
	tr := NewTranslator()
	for _, line := range []string{
		`{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"spawn","name":"Agent","input":{"description":"Explore"}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"a","tool_use_id":"spawn","run_id":"r1"}`,
		`{"type":"system","subtype":"task_progress","task_id":"a","usage":{"tool_uses":2}}`,
		`{"type":"system","subtype":"task_notification","task_id":"a","run_id":"r1","status":"completed","usage":{"tool_uses":2}}`,
		`{"type":"system","subtype":"task_started","task_id":"a","run_id":"r2"}`,
		`{"type":"system","subtype":"task_progress","task_id":"a","run_id":"r2","usage":{"tool_uses":3}}`,
		`{"type":"system","subtype":"task_notification","task_id":"a","run_id":"r2","status":"completed","usage":{"tool_uses":3}}`,
	} {
		tr.Line([]byte(line))
	}
	card := tr.agentTasks["a"].body
	if card["turnCount"] != 2 || card["toolCount"] != 5 {
		t.Fatalf("lifetime totals: %v", card)
	}
}

func TestControlRequestIdentifiesChildByNativeAgentID(t *testing.T) {
	tr := NewTranslator()
	tr.agentTasks = map[string]*tool{"child": {id: "spawn"}}
	res := tr.Line([]byte(`{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","agent_id":"child","tool_name":"Bash","input":{"command":"ls"}}}`))
	if len(res.Events) != 1 || res.Events[0].Request == nil || res.Events[0].Request.ParentKey != "tool:spawn" {
		t.Fatal("expected only a child-owned request", res.Events)
	}
}

func taskEnds(events []session.AdapterEvent) []session.TaskEnd {
	var out []session.TaskEnd
	for _, e := range events {
		if e.Kind == session.EventTaskEnded {
			out = append(out, *e.TaskEnd)
		}
	}
	return out
}

// In the order the CLI sends them (testdata/t3): the list empties first, then task_updated
// says it completed and when, then the notification gives the exit code. Each end is passed on
// as the CLI's own word; the exit code only from the notification's summary.
func TestBackgroundCommandEndsAsTheCLISaid(t *testing.T) {
	tr := NewTranslator()
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_b","name":"Bash","input":{"command":"docker build -t outpost:dev .","description":"Build image","run_in_background":true}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash","description":"Build image"}]}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"toolu_b","description":"Build image","task_type":"local_bash","is_backgrounded":true}`))
	tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b","content":"Command running in background with ID: b1. Output is being written to: /tmp/x/tasks/b1.output."}]}}`))
	if got := tr.Tasks(); len(got) != 1 || got[0].Command != "docker build -t outpost:dev ." || got[0].Title != "Build image" || !got[0].CanStop {
		t.Fatalf("listed: %+v", got)
	}

	left := tr.Line([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`))
	if len(taskEnds(left.Events)) != 0 {
		t.Fatalf("leaving the list is not an end: %+v", left.Events)
	}
	updated := taskEnds(tr.Line([]byte(`{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"completed","end_time":1790285131896}}`)).Events)
	if len(updated) != 1 || updated[0].Status != session.TaskCompleted || updated[0].ExitCode != nil || updated[0].EndedAt == nil || updated[0].EndedAt.UnixMilli() != 1790285131896 {
		t.Fatalf("task_updated: %+v", updated)
	}
	notified := taskEnds(tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"b1","tool_use_id":"toolu_b","status":"completed","output_file":"/tmp/x/tasks/b1.output","summary":"Background command \"Build image\" completed (exit code 1)"}`)).Events)
	if len(notified) != 1 || notified[0].ID != "b1" || notified[0].Key != "tool:toolu_b" || notified[0].ExitCode == nil || *notified[0].ExitCode != 1 {
		t.Fatalf("task_notification: %+v", notified)
	}
	if file := tr.EndedFile("b1"); file != "/tmp/x/tasks/b1.output" || tr.EndedFile("b1") != "" {
		t.Fatalf("the ended command's file is handed over once: %q", file)
	}

	// As Claude Code 2.1.335 words a failure.
	if ends := taskEnds(tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"b3","tool_use_id":"toolu_c","status":"failed","summary":"Background command \"Smoke loop\" failed with exit code 3"}`)).Events); len(ends) != 1 || ends[0].Status != session.TaskFailed || ends[0].ExitCode == nil || *ends[0].ExitCode != 3 {
		t.Fatalf("failed with an exit code: %+v", ends)
	}

	// A killed one is stopped, and a running patch is not an end.
	if ends := taskEnds(tr.Line([]byte(`{"type":"system","subtype":"task_updated","task_id":"b2","patch":{"status":"running"}}`)).Events); len(ends) != 0 {
		t.Fatalf("a running patch: %+v", ends)
	}
	if ends := taskEnds(tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"b2","status":"killed","summary":"Background command \"x\" was stopped"}`)).Events); len(ends) != 1 || ends[0].Status != session.TaskStopped || ends[0].ExitCode != nil {
		t.Fatalf("killed: %+v", ends)
	}
}

// Output is read from where the last read stopped, the end of a long file only (said to be
// cut), and once a command has ended its file is read to the end and then left alone.
func TestCommandOutputIsReadAsItGrows(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b1.output")
	rt := &runtime{}
	_ = os.WriteFile(p, []byte("one\n"), 0o600)
	if e := rt.readOutput("b1", p, false); e == nil || e.TaskOutput.Text != "one\n" || e.TaskOutput.Skipped {
		t.Fatalf("first read: %+v", e)
	}
	if e := rt.readOutput("b1", p, false); e != nil {
		t.Fatalf("nothing new: %+v", e.TaskOutput)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("two\n")
	_ = f.Close()
	if e := rt.readOutput("b1", p, true); e == nil || e.TaskOutput.Text != "two\n" {
		t.Fatalf("final read: %+v", e)
	}
	_ = os.WriteFile(p, []byte("one\ntwo\nthree\n"), 0o600)
	if e := rt.readOutput("b1", p, false); e != nil {
		t.Fatalf("read after the end: %+v", e.TaskOutput)
	}

	big := filepath.Join(t.TempDir(), "big.output")
	_ = os.WriteFile(big, []byte(strings.Repeat("x\n", session.TaskOutputKeep)), 0o600)
	if e := rt.readOutput("big", big, false); e == nil || !e.TaskOutput.Skipped || len(e.TaskOutput.Text) != session.TaskOutputKeep {
		t.Fatalf("a long file: %+v", e != nil && e.TaskOutput.Skipped)
	}
}
