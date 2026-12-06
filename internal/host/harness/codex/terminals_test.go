package codex

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// rig is a runtime with its translator and feed, fed Codex frames as its reader would be.
func rig(t *testing.T) *runtime {
	rt := &runtime{tr: NewTranslator(), out: feed.New()}
	t.Cleanup(rt.out.Stop)
	return rt
}

// take takes in one frame as the reader does: the translator under rt.mu, its events out, and
// each one's word on a terminal after it. It returns what the terminals added.
func (rt *runtime) take(frame string) []session.AdapterEvent {
	rt.mu.Lock()
	res := rt.tr.Frame([]byte(frame))
	rt.mu.Unlock()
	var sent []session.AdapterEvent
	for _, e := range res.Events {
		rt.out.Send(e)
		sent = append(sent, rt.terminalEnded(e)...)
	}
	return sent
}

func delta(item, text string) string {
	b, _ := json.Marshal(map[string]any{"method": "item/commandExecution/outputDelta", "params": map[string]any{"itemId": item, "delta": text}})
	return string(b)
}

func completed(item, status string, output *string, code *int) string {
	b, _ := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{"item": map[string]any{
		"type": "commandExecution", "id": item, "command": "npm run dev", "status": status, "aggregatedOutput": output, "exitCode": code}}})
	return string(b)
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

// taskEvents is what the feed carried for tasks, in order, until it has been quiet a moment.
func taskEvents(rt *runtime) []session.AdapterEvent {
	var got []session.AdapterEvent
	for {
		select {
		case e := <-rt.out.Events():
			if e.Kind == session.EventTasks || e.Kind == session.EventTaskOutput || e.Kind == session.EventTaskEnded {
				got = append(got, e)
			}
		case <-time.After(150 * time.Millisecond):
			return got
		}
	}
}

func ptr[T any](v T) *T { return &v }

// A terminal's output is passed on as it streams. When its item completes only to hand the
// terminal back, the aggregate (with what was returned to the agent and never streamed)
// replaces what was kept and the terminal runs on; its end comes with its exit code and the
// whole of its output, and nothing after.
func TestBackgroundTerminalOutputAndEnd(t *testing.T) {
	rt := rig(t)
	listed := []listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}}
	rt.take(delta("item-1", "booting\n"))
	rt.publishTerminals(listed)
	rt.take(completed("item-1", "completed", ptr("booting\nready\n"), nil))
	rt.take(delta("item-1", "request 1\n"))
	rt.publishTerminals(listed)
	rt.publishTerminals(listed)
	rt.take(delta("item-1", "request 2\n"))
	rt.take(completed("item-1", "failed", ptr("booting\nready\nrequest 1\nrequest 2\n"), ptr(2)))
	rt.publishTerminals(nil)
	rt.take(completed("item-1", "failed", ptr("again"), ptr(2)))

	got := taskEvents(rt)
	var steps []string
	for _, e := range got {
		switch e.Kind {
		case session.EventTasks:
			steps = append(steps, fmt.Sprintf("tasks %d", len(e.Tasks)))
		case session.EventTaskOutput:
			steps = append(steps, fmt.Sprintf("output %q replace=%v cut=%v", e.TaskOutput.Text, e.TaskOutput.Replace, e.TaskOutput.Skipped))
		case session.EventTaskEnded:
			steps = append(steps, fmt.Sprintf("ended %s %d", e.TaskEnd.Status, *e.TaskEnd.ExitCode))
		}
	}
	want := []string{
		"tasks 1",
		`output "booting\n" replace=false cut=false`,
		`output "booting\nready\n" replace=true cut=false`,
		"tasks 1", // its latest line changed
		`output "request 1\n" replace=false cut=false`,
		`output "booting\nready\nrequest 1\nrequest 2\n" replace=true cut=false`,
		"ended failed 2",
		"tasks 0",
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(want, "\n"))
	}
}

// Without Codex's aggregate, the completed item's streamed text is all there is: only what the
// last poll didn't pass on is added, so nothing is lost or said twice.
func TestATerminalEndWithoutAggregateAddsOnlyTheRest(t *testing.T) {
	rt := rig(t)
	listed := []listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}}
	rt.publishTerminals(listed)
	rt.take(delta("item-1", "one\n"))
	rt.publishTerminals(listed)
	rt.take(delta("item-1", "two\n"))
	out, end := ends(rt.take(completed("item-1", "completed", nil, ptr(0))))
	if out != "two\n" || end == nil || end.Status != session.TaskCompleted {
		t.Fatalf("the end: %q %+v", out, end)
	}
	if rt.take(completed("item-1", "completed", nil, ptr(0))) != nil {
		t.Fatal("ended twice")
	}
	if rt.take(completed("not-a-terminal", "failed", nil, ptr(1))) != nil {
		t.Fatal("a foreground command is not a task")
	}
}

// A terminal is listed before any of its output goes out: the session drops output for a task
// it doesn't know, and the poll has already moved past it.
func TestATerminalIsListedBeforeItsOutput(t *testing.T) {
	rt := rig(t)
	rt.take(delta("item-1", "starting\n"))
	listed := []listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}}
	rt.publishTerminals(listed)
	rt.publishTerminals(listed)
	got := taskEvents(rt)
	if len(got) != 2 || got[0].Kind != session.EventTasks || got[1].Kind != session.EventTaskOutput || got[1].TaskOutput.Text != "starting\n" {
		t.Fatalf("events: %+v", got)
	}
}

// Codex can acknowledge a stop before the command's own last word. The stop stands, and the
// exit code and output that come after are still passed on, once.
func TestAStoppedTerminalStillGetsItsLastWord(t *testing.T) {
	rt := rig(t)
	rt.publishTerminals([]listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}})
	taskEvents(rt)
	rt.askStop("p1")
	rt.stopAnswered("p1", "item-1", true)
	if _, end := ends(taskEvents(rt)); end == nil || end.Status != session.TaskStopped || end.ExitCode != nil {
		t.Fatalf("the acknowledged stop: %+v", end)
	}
	out, end := ends(rt.take(completed("item-1", "failed", ptr("serving\nterminated\n"), ptr(143))))
	if end == nil || end.Status != session.TaskStopped || end.ExitCode == nil || *end.ExitCode != 143 || out != "serving\nterminated\n" {
		t.Fatalf("the command's last word: %q %+v", out, end)
	}
	if again := rt.take(completed("item-1", "failed", ptr("serving\nterminated\n"), ptr(143))); len(again) != 0 {
		t.Fatalf("passed on twice: %+v", again)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if again := rt.terminalEnd("p1", "item-1", session.TaskStopped, nil, nil); len(again) != 0 {
		t.Fatalf("a bare end after the last word: %+v", again)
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
	// Its last output comes after the stop was acknowledged: kept, and the task stays stopped.
	r.output(id, "test-terminal", func(p session.TaskOutputPage) bool { return strings.HasSuffix(p.Text, "signal: terminated\n") })
	if s, _ := r.store.Session(r.ctx, id); s.RecentTasks[0].Status != session.TaskStopped || s.RecentTasks[0].ExitCode != nil {
		t.Fatalf("after its last output: %+v", s.RecentTasks[0])
	}
}

// output is what the session kept of a task's output, once it is not empty.
func (r *cliRig) output(id, task string, done func(session.TaskOutputPage) bool) session.TaskOutputPage {
	r.t.Helper()
	for {
		page, err := r.svc.TaskOutput(r.ctx, id, task)
		if err == nil && done(page) {
			return page
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-r.ctx.Done():
			r.t.Fatalf("timed out waiting for %s's output; last %+v %v", task, page, err)
		}
	}
}

// Through the stand-in app-server, whose polls and notifications cross: what a server printed
// before its terminal was first listed is kept, what it printed when its terminal was handed
// back is kept too, and its end brings its exit code and all of its output.
func TestABackgroundServerKeepsAllItPrinted(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_codex_serve"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "mode": session.ModeAuto, "prompt": "Serve in the background", "messageId": "msg-1"})
	s := r.until(id, "the server to be listed", func(s *session.Session) bool { return len(s.BackgroundTasks) == 1 })
	task := s.BackgroundTasks[0].ID
	if first := r.output(id, task, func(p session.TaskOutputPage) bool { return p.Text != "" }); first.Text != "booting\n" || first.Truncated {
		t.Fatalf("what it printed before it was listed: %+v", first)
	}
	s = r.until(id, "the server to end", func(s *session.Session) bool {
		return len(s.RecentTasks) == 1 && s.RecentTasks[0].Status != session.TaskRunning
	})
	if got := s.RecentTasks[0]; got.Status != session.TaskFailed || got.ExitCode == nil || *got.ExitCode != 1 || got.EndedAt == nil {
		t.Fatalf("ended: %+v", got)
	}
	if page, _ := r.svc.TaskOutput(r.ctx, id, task); page.Text != "booting\nready\nrequest 1\nrequest 2\n" || page.Truncated || page.Status != session.TaskFailed {
		t.Fatalf("all it printed: %+v", page)
	}
}

// Stopped through the stand-in, which acknowledges before the command's last word: the task
// stays stopped and still gets that word's exit code and output.
func TestAStoppedServerGetsItsLastWord(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_codex_serve_stop"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "mode": session.ModeAuto, "prompt": "Serve and stop", "messageId": "msg-1"})
	s := r.until(id, "the server to be listed", func(s *session.Session) bool { return len(s.BackgroundTasks) == 1 })
	task := s.BackgroundTasks[0].ID
	r.output(id, task, func(p session.TaskOutputPage) bool { return strings.HasSuffix(p.Text, "request 1\n") })
	r.cmd(id, "task.stop", map[string]any{"taskId": task})
	s = r.until(id, "the stop and the last word", func(s *session.Session) bool {
		return len(s.RecentTasks) == 1 && s.RecentTasks[0].ExitCode != nil
	})
	if got := s.RecentTasks[0]; got.Status != session.TaskStopped || *got.ExitCode != 143 {
		t.Fatalf("stopped: %+v", got)
	}
	r.output(id, task, func(p session.TaskOutputPage) bool {
		return p.Text == "booting\nready\nrequest 1\nterminated\n" && !p.Truncated
	})
}

// From an independent review: the native completion translator, not a synthetic item, with
// the poller having passed on part of the output first.
func TestReviewNativeCompletionKeepsFinalOutput(t *testing.T) {
	for _, watched := range []bool{false, true} { // as the review wrote it, and as a poll leaves it
		rt := rig(t)
		rt.terminalOf = map[string]string{"i": "p"}
		if watched {
			rt.tr.WatchOutput("i")
		}
		reviewNativeCompletion(t, rt)
	}
}

func reviewNativeCompletion(t *testing.T, rt *runtime) {
	t.Helper()
	rt.tr.builder("i").WriteString("first\n")
	rt.terminalOutput("p", "i", false)
	rt.tr.Frame([]byte(`{"method":"item/commandExecution/outputDelta","params":{"itemId":"i","delta":"last\n"}}`))
	res := rt.tr.Frame([]byte(`{"method":"item/completed","params":{"item":{"id":"i","type":"commandExecution","command":"make","status":"completed","aggregatedOutput":"first\nlast\n","exitCode":0}}}`))
	var output string
	var end *session.TaskEnd
	for _, e := range res.Events {
		o, n := ends(rt.terminalEnded(e))
		output += o
		if n != nil {
			end = n
		}
	}
	if !strings.Contains(output, "last\n") || end == nil || end.Status != session.TaskCompleted {
		t.Fatalf("final retained bytes = %q, want last newline; end=%+v", output, end)
	}
}

// The same without Codex's aggregate: the streamed rest still arrives.
func TestReviewNativeCompletionWithoutAggregateKeepsFinalOutput(t *testing.T) {
	rt := rig(t)
	rt.terminalOf = map[string]string{"i": "p"}
	rt.tr.WatchOutput("i")
	rt.tr.builder("i").WriteString("first\n")
	rt.terminalOutput("p", "i", false)
	rt.tr.Frame([]byte(`{"method":"item/commandExecution/outputDelta","params":{"itemId":"i","delta":"last\n"}}`))
	res := rt.tr.Frame([]byte(`{"method":"item/completed","params":{"item":{"id":"i","type":"commandExecution","command":"make","status":"completed","exitCode":0}}}`))
	var output string
	for _, e := range res.Events {
		o, _ := ends(rt.terminalEnded(e))
		output += o
	}
	if output != "last\n" {
		t.Fatalf("final retained bytes = %q, want only the rest", output)
	}
}

// A stop Codex refuses is not a stop: the command's own end is how it ended.
func TestARefusedStopLeavesTheTaskItsOwnEnd(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_codex_serve_refuse"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "mode": session.ModeAuto, "prompt": "Serve and refuse a stop", "messageId": "msg-1"})
	s := r.until(id, "the server to be listed", func(s *session.Session) bool { return len(s.BackgroundTasks) == 1 })
	task := s.BackgroundTasks[0].ID
	r.cmd(id, "task.stop", map[string]any{"taskId": task})
	s = r.until(id, "the server to end", func(s *session.Session) bool {
		return len(s.RecentTasks) == 1 && s.RecentTasks[0].Status != session.TaskRunning
	})
	if got := s.RecentTasks[0]; got.Status != session.TaskFailed || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Fatalf("ended: %+v", got)
	}
}

// After an acknowledged stop, what comes later is passed on for what it adds: output once,
// then an exit code once, and nothing for a repeat.
func TestAStoppedTerminalTakesEachLaterFactOnce(t *testing.T) {
	rt := rig(t)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if _, end := ends(rt.terminalEnd("p1", "i", session.TaskStopped, nil, nil)); end == nil {
		t.Fatal("the stop")
	}
	out, end := ends(rt.terminalEnd("p1", "i", session.TaskStopped, nil, &session.TaskOutput{ID: "p1", Text: "bye\n", Replace: true}))
	if out != "bye\n" || end == nil || end.ExitCode != nil {
		t.Fatalf("the output: %q %+v", out, end)
	}
	out, end = ends(rt.terminalEnd("p1", "i", session.TaskStopped, ptr(143), &session.TaskOutput{ID: "p1", Text: "bye\n", Replace: true}))
	if out != "" || end == nil || end.ExitCode == nil || *end.ExitCode != 143 {
		t.Fatalf("the exit code, without the output again: %q %+v", out, end)
	}
	if again := rt.terminalEnd("p1", "i", session.TaskStopped, ptr(143), nil); len(again) != 0 {
		t.Fatalf("a repeat: %+v", again)
	}
}

// A command whose item completes before a poll first lists its terminal is not lost: when the
// terminal is listed its output and, if it ended, its end follow the list.
func TestACompletionBeforeTheFirstPollIsKept(t *testing.T) {
	rt := rig(t)
	rt.take(delta("item-1", "booting\n"))
	rt.take(completed("item-1", "completed", ptr("booting\nready\n"), nil)) // handed back
	rt.take(delta("item-1", "request 1\n"))
	rt.publishTerminals([]listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}})
	rt.take(completed("item-2", "failed", ptr("boom\n"), ptr(2))) // ended before it was ever listed
	rt.publishTerminals([]listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}, {Command: "make", ItemID: "item-2", ProcessID: "p2"}})
	var steps []string
	for _, e := range taskEvents(rt) {
		switch e.Kind {
		case session.EventTasks:
			steps = append(steps, fmt.Sprintf("tasks %d", len(e.Tasks)))
		case session.EventTaskOutput:
			steps = append(steps, fmt.Sprintf("%s output %q replace=%v", e.TaskOutput.ID, e.TaskOutput.Text, e.TaskOutput.Replace))
		case session.EventTaskEnded:
			steps = append(steps, fmt.Sprintf("%s ended %s %d", e.TaskEnd.ID, e.TaskEnd.Status, *e.TaskEnd.ExitCode))
		}
	}
	want := []string{
		"tasks 1",
		`p1 output "booting\nready\n" replace=true`,
		`p1 output "request 1\n" replace=false`,
		"tasks 2",
		`p2 output "boom\n" replace=true`,
		"p2 ended failed 2",
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(want, "\n"))
	}
}

// While Codex is being asked to stop a terminal, its command's end waits for the answer: a
// refusal leaves the command's own outcome, and a stop takes the code and output it brought.
func TestAnEndWhileAStopIsAskedWaitsForTheAnswer(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		rt := rig(t)
		rt.publishTerminals([]listedTerminal{{Command: "npm run dev", ItemID: "item-1", ProcessID: "p1"}})
		rt.askStop("p1")
		if got := rt.take(completed("item-1", "failed", ptr("bye\n"), ptr(1))); len(got) != 0 {
			t.Fatalf("ended before the answer: %+v", got)
		}
		rt.stopAnswered("p1", "item-1", stopped)
		var ends []session.TaskEnd
		var out string
		for _, e := range taskEvents(rt) {
			switch e.Kind {
			case session.EventTaskEnded:
				ends = append(ends, *e.TaskEnd)
			case session.EventTaskOutput:
				out += e.TaskOutput.Text
			}
		}
		want := session.TaskFailed
		if stopped {
			want = session.TaskStopped
		}
		if len(ends) != 1 || ends[0].Status != want || ends[0].ExitCode == nil || *ends[0].ExitCode != 1 || out != "bye\n" {
			t.Fatalf("stopped=%v: ends %+v, output %q", stopped, ends, out)
		}
	}
}

// The list answer names a terminal, the reader takes in its command's completion before the
// poller publishes that answer, and the next list is empty. The end it saw still goes out,
// after the terminal is registered and before it leaves the list, so the session records how
// it ended instead of Outcome unknown.
func TestACompletionBeforeItsTerminalIsRegistered(t *testing.T) {
	rt := rig(t)
	listed := []listedTerminal{{Command: "make", ItemID: "item-1", ProcessID: "p1"}} // the list RPC's answer
	rt.take(delta("item-1", "building\n"))
	rt.take(completed("item-1", "completed", ptr("building\ndone\n"), ptr(0))) // the reader, first
	rt.publishTerminals(listed)                                                // the poller, late
	rt.publishTerminals(nil)
	var steps []string
	for _, e := range taskEvents(rt) {
		switch e.Kind {
		case session.EventTasks:
			steps = append(steps, fmt.Sprintf("tasks %d", len(e.Tasks)))
		case session.EventTaskOutput:
			steps = append(steps, fmt.Sprintf("output %q replace=%v", e.TaskOutput.Text, e.TaskOutput.Replace))
		case session.EventTaskEnded:
			steps = append(steps, fmt.Sprintf("ended %s %d", e.TaskEnd.Status, *e.TaskEnd.ExitCode))
		}
	}
	want := []string{"tasks 1", `output "building\ndone\n" replace=true`, "ended completed 0", "tasks 0"}
	if !slices.Equal(steps, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(want, "\n"))
	}
}
