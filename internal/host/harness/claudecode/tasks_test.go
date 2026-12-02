package claudecode

import (
	"os"
	"path/filepath"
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
