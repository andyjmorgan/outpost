package session

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func recentTask(s *Session, id string) *BackgroundTask {
	for i := range s.RecentTasks {
		if s.RecentTasks[i].ID == id {
			return &s.RecentTasks[i]
		}
	}
	return nil
}

// A command's outcome comes only from the harness. Claude Code drops a task from its list
// before it says how it ended; Codex can say it ended while its list still has it; and a
// process that exits says nothing about what it left running.
func TestBackgroundCommandsKeepOnlyTheOutcomeTheHarnessReported(t *testing.T) {
	r := newRig(t, false)
	id := r.start("run things in the background")
	rt := r.untilCalls(1)
	listed := func(ids ...string) []BackgroundTask {
		var tasks []BackgroundTask
		for _, id := range ids {
			tasks = append(tasks, BackgroundTask{ID: id, Kind: "command", Title: "job " + id, Command: "make " + id, Cwd: "/w", CanStop: true})
		}
		return tasks
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: listed("fails", "stopped", "orphan", "vanishes")}
	rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: "fails", Text: "step 1\n"}}
	rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: "fails", Text: "error: no space\n"}}
	s := r.until(id, "four running", func(s *Session) bool { return len(s.BackgroundTasks) == 4 })
	if s.BackgroundTasks[0].Status != TaskRunning || s.BackgroundTasks[0].Command != "make fails" || s.BackgroundTasks[0].Cwd != "/w" {
		t.Fatalf("running task: %+v", s.BackgroundTasks[0])
	}

	// Dropped from the list first: unknown, and not done.
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: listed("stopped", "orphan")}
	s = r.until(id, "two retired", func(s *Session) bool { return len(s.RecentTasks) == 2 })
	for _, gone := range []string{"fails", "vanishes"} {
		if task := recentTask(s, gone); task == nil || task.Status != TaskUnknown || task.ExitCode != nil || task.EndedAt != nil || task.CanStop {
			t.Fatalf("%s after leaving the list: %+v", gone, task)
		}
	}
	// Then its end: "completed", and its exit code, which makes it a failure.
	ended := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "fails", Status: TaskCompleted, EndedAt: &ended}}
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "fails", Status: TaskCompleted, ExitCode: ptr(1)}}
	s = r.until(id, "the failure", func(s *Session) bool { task := recentTask(s, "fails"); return task != nil && task.Status == TaskFailed })
	if task := recentTask(s, "fails"); *task.ExitCode != 1 || !task.EndedAt.Equal(ended) {
		t.Fatalf("failed task: %+v", task)
	}

	// Stopped while still listed; a stale list that still has it does not start it again.
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "stopped", Status: TaskStopped}}
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: listed("stopped", "orphan")}
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "stopped", Status: TaskFailed, ExitCode: ptr(143)}}
	s = r.until(id, "the stop", func(s *Session) bool {
		return recentTask(s, "stopped") != nil && recentTask(s, "stopped").ExitCode != nil
	})
	if task := recentTask(s, "stopped"); task.Status != TaskStopped || task.EndedAt == nil || len(s.BackgroundTasks) != 1 {
		t.Fatalf("stopped task: %+v, running %+v", task, s.BackgroundTasks)
	}

	// The process exits with one still running.
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	close(rt.events)
	s = r.until(id, "the orphan retired", func(s *Session) bool { return len(s.BackgroundTasks) == 0 && recentTask(s, "orphan") != nil })
	if task := recentTask(s, "orphan"); task.Status != TaskUnknown || task.ExitCode != nil {
		t.Fatalf("orphan: %+v", task)
	}
	if s.RecentTasks[0].ID != "orphan" {
		t.Fatalf("newest first: %+v", s.RecentTasks)
	}

	// The output outlives the task, and survives the process.
	out, err := r.svc.TaskOutput(r.ctx, id, "fails")
	if err != nil || out.Text != "step 1\nerror: no space\n" || out.Truncated || out.Status != TaskFailed {
		t.Fatalf("output: %+v %v", out, err)
	}
	if _, err := r.svc.TaskOutput(r.ctx, id, "never"); !isCode(err, "not_found") {
		t.Fatalf("an unknown task: %v", err)
	}
}

func isCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// Ended commands are kept up to a limit, and the output of one let go goes with it.
func TestRecentTasksAreBounded(t *testing.T) {
	r := newRig(t, false)
	id := r.start("many")
	rt := r.untilCalls(1)
	n := recentTaskLimit + 3
	for i := range n {
		task := fmt.Sprintf("t%d", i)
		rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: task, Kind: "command", Title: task}}}
		rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: task, Text: task + "\n"}}
		rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: task, Status: TaskCompleted, ExitCode: ptr(0)}}
	}
	last := fmt.Sprintf("t%d", n-1)
	s := r.until(id, "the last one ended", func(s *Session) bool {
		return recentTask(s, last) != nil && recentTask(s, last).Status == TaskCompleted
	})
	if len(s.RecentTasks) != recentTaskLimit || s.RecentTasks[0].ID != last {
		t.Fatalf("kept %d, newest %s", len(s.RecentTasks), s.RecentTasks[0].ID)
	}
	if out, _ := r.store.TaskOutput(r.ctx, id, "t0"); out.Text != "" {
		t.Fatalf("output of a task no longer kept: %q", out.Text)
	}
	if out, _ := r.store.TaskOutput(r.ctx, id, last); out.Text != last+"\n" {
		t.Fatalf("output of a kept task: %q", out.Text)
	}
}

// task.stop reaches the harness only for a task it can stop on its own.
func TestStopOnlyWhatTheHarnessCanStopAlone(t *testing.T) {
	r := newRig(t, false)
	id := r.start("two tasks")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "a", Kind: "command", CanStop: true}, {ID: "b", Kind: "command"}}}
	r.until(id, "listed", func(s *Session) bool { return len(s.BackgroundTasks) == 2 })
	if _, err := r.cmd(id, "task.stop", map[string]string{"taskId": "b"}); !isCode(err, "conflict") {
		t.Fatalf("stopping what cannot be stopped alone: %v", err)
	}
	r.must(r.cmd(id, "task.stop", map[string]string{"taskId": "a"}))
	deadline := time.After(5 * time.Second)
	for !strings.Contains(strings.Join(rt.Calls(), ","), "stop:a") {
		select {
		case <-deadline:
			t.Fatalf("calls: %v", rt.Calls())
		case <-time.After(2 * time.Millisecond):
		}
	}
	if strings.Contains(strings.Join(rt.Calls(), ","), "stop:b") {
		t.Fatalf("stopped the other task: %v", rt.Calls())
	}
}

// What is kept of output is its end, from a line, and says so when it is not all of it.
func TestRetainedOutputIsBoundedAndHonest(t *testing.T) {
	r := newRig(t, false)
	line := strings.Repeat("é", 50) + "\n" // two-byte runes, so a byte cut could split one
	var all strings.Builder
	for i := 0; all.Len() < TaskOutputKeep*2; i++ {
		chunk := fmt.Sprintf("%06d %s", i, line)
		all.WriteString(chunk)
		if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: "t", Text: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := r.store.TaskOutput(r.ctx, "s", "t")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Text) > TaskOutputKeep || !strings.HasSuffix(all.String(), out.Text) {
		t.Fatalf("kept %d bytes, truncated %v", len(out.Text), out.Truncated)
	}
	if !utf8.ValidString(out.Text) || !strings.HasPrefix(all.String()[len(all.String())-len(out.Text)-1:], "\n") {
		t.Fatalf("does not start at a line: %q", out.Text[:40])
	}

	// The harness itself left some out: it is never all of it, however little is kept.
	if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: "u", Text: "tail\n", Skipped: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: "u", Text: "more\n"}); err != nil {
		t.Fatal(err)
	}
	if out, _ := r.store.TaskOutput(r.ctx, "s", "u"); !out.Truncated || out.Text != "tail\nmore\n" {
		t.Fatalf("skipped output: %+v", out)
	}

	// A chunk the adapter already cut to size starts where a line (or at least a character)
	// does, as what Outpost cuts itself does.
	for in, want := range map[string]string{"é partial line\nnext\n"[1:]: "next\n", "é and no newline"[1:]: " and no newline"} {
		if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: "v", Text: in, Skipped: true, Replace: true}); err != nil {
			t.Fatal(err)
		}
		if out, _ := r.store.TaskOutput(r.ctx, "s", "v"); !out.Truncated || out.Text != want || !utf8.ValidString(out.Text) {
			t.Fatalf("cut chunk %q kept as %+v", in, out)
		}
	}

	// The harness's complete final output replaces what was pieced together.
	if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: "u", Text: "all\nof it\n", Replace: true}); err != nil {
		t.Fatal(err)
	}
	if out, _ := r.store.TaskOutput(r.ctx, "s", "u"); out.Truncated || out.Text != "all\nof it\n" {
		t.Fatalf("replaced output: %+v", out)
	}
}

// A session's tasks together keep at most TaskOutputSessionKeep of output: the ones that
// printed least recently are let go first, and then say their output is not all there.
func TestRetainedOutputIsBoundedPerSession(t *testing.T) {
	r := newRig(t, false)
	chunk := strings.Repeat("x", TaskOutputKeep-1) + "\n"
	n := TaskOutputSessionKeep/TaskOutputKeep + 2
	for i := range n {
		if err := r.store.AppendTaskOutput(r.ctx, "s", TaskOutput{ID: fmt.Sprintf("t%d", i), Text: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	total := 0
	for i := range n {
		out, _ := r.store.TaskOutput(r.ctx, "s", fmt.Sprintf("t%d", i))
		total += len(out.Text)
		if out.Text == "" && !out.Truncated {
			t.Fatalf("t%d was let go without saying so", i)
		}
	}
	if total > TaskOutputSessionKeep {
		t.Fatalf("kept %d bytes across the session", total)
	}
	if out, _ := r.store.TaskOutput(r.ctx, "s", "t0"); out.Text != "" {
		t.Fatal("the oldest output was kept over the newest")
	}
	if out, _ := r.store.TaskOutput(r.ctx, "s", fmt.Sprintf("t%d", n-1)); out.Text != chunk || out.Truncated {
		t.Fatal("the newest output was let go")
	}
	if other, _ := r.store.TaskOutput(r.ctx, "other", "t0"); other.Text != "" {
		t.Fatal("another session's budget was touched")
	}
}

// Every session update carries the whole task list, so each task's text and the recent ones
// together are bounded.
func TestTaskTextInTheSessionIsBounded(t *testing.T) {
	sess := &Session{}
	long := strings.Repeat("é", 4<<10)
	sess.setRunning([]BackgroundTask{{ID: "big", Kind: "command", Title: long, Command: long, Cwd: long, Output: long}})
	got := sess.BackgroundTasks[0]
	if len(got.Title) > titleKeep || len(got.Command) > commandKeep || len(got.Cwd) > cwdKeep || len(got.Output) > lineKeep || !utf8.ValidString(got.Command) {
		t.Fatalf("running task text: %d %d %d %d", len(got.Title), len(got.Command), len(got.Cwd), len(got.Output))
	}
	for i := range recentTaskLimit {
		sess.setRunning([]BackgroundTask{{ID: fmt.Sprint(i), Kind: "command", Title: long, Command: long}})
	}
	sess.setRunning(nil)
	size := 0
	for _, r := range sess.RecentTasks {
		size += r.size()
	}
	if size > recentKeep || len(sess.RecentTasks) == 0 || sess.RecentTasks[0].ID != fmt.Sprint(recentTaskLimit-1) {
		t.Fatalf("%d recent tasks, %d bytes, newest %v", len(sess.RecentTasks), size, sess.RecentTasks[0].ID)
	}
}

// A harness that gives a new task an id it used before (a Codex process id after its
// app-server restarted): the new task does not inherit the old one's log or details, and the
// old one's late word does not end the new one.
func TestAReusedTaskIDIsANewTask(t *testing.T) {
	r := newRig(t, false)
	id := r.start("reuse")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "first", Type: "command", Status: ItemRunning, Body: body(map[string]string{"command": "make a"})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "second", Type: "command", Status: ItemRunning, Body: body(map[string]string{"command": "make b"})}}
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "42", Key: "first", Kind: "command", Command: "make a", CanStop: true}}}
	rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: "42", Text: "old log\n"}}
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "42", Key: "first", Status: TaskCompleted, ExitCode: ptr(0)}}
	r.until(id, "the first one ended", func(s *Session) bool {
		return recentTask(s, "42") != nil && recentTask(s, "42").Status == TaskCompleted
	})

	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "42", Key: "second", Kind: "command", Command: "make b", CanStop: true}}}
	s := r.until(id, "the second one running", func(s *Session) bool { return len(s.BackgroundTasks) == 1 })
	if s.BackgroundTasks[0].Command != "make b" || recentTask(s, "42") != nil {
		t.Fatalf("running %+v, recent %+v", s.BackgroundTasks, s.RecentTasks)
	}
	if out, _ := r.svc.TaskOutput(r.ctx, id, "42"); out.Text != "" || out.Status != TaskRunning {
		t.Fatalf("the new task inherited the old log: %+v", out)
	}
	// The old one's late word names its own item: the new one runs on.
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "42", Key: "first", Status: TaskFailed}}
	rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: "42", Text: "new log\n"}}
	deadline := time.After(5 * time.Second)
	for {
		if out, _ := r.svc.TaskOutput(r.ctx, id, "42"); out.Text == "new log\n" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the new task's output never arrived")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if s, _ := r.store.Session(r.ctx, id); len(s.BackgroundTasks) != 1 || s.BackgroundTasks[0].Status != TaskRunning || len(s.RecentTasks) != 0 {
		t.Fatalf("after the old one's late word: running %+v, recent %+v", s.BackgroundTasks, s.RecentTasks)
	}
}

// How a task ended is settled by the strongest word, whatever the order: a stop stands, and a
// failure, by status or by exit code, outweighs a completion.
func TestTheStrongestEndStands(t *testing.T) {
	cases := []struct {
		name string
		ends []TaskEnd
		want string
		code *int
	}{
		{"completed then failed with no code", []TaskEnd{{Status: TaskCompleted}, {Status: TaskFailed}}, TaskFailed, nil},
		{"failed then completed", []TaskEnd{{Status: TaskFailed}, {Status: TaskCompleted}}, TaskFailed, nil},
		{"completed then a non-zero code", []TaskEnd{{Status: TaskCompleted}, {Status: TaskCompleted, ExitCode: ptr(2)}}, TaskFailed, ptr(2)},
		{"completed with zero", []TaskEnd{{Status: TaskCompleted, ExitCode: ptr(0)}}, TaskCompleted, ptr(0)},
		{"stopped then failed", []TaskEnd{{Status: TaskStopped}, {Status: TaskFailed, ExitCode: ptr(143)}}, TaskStopped, ptr(143)},
		{"unknown then completed", []TaskEnd{{Status: TaskCompleted}}, TaskCompleted, nil},
	}
	for _, c := range cases {
		task := BackgroundTask{ID: "t", Status: TaskUnknown}
		for _, e := range c.ends {
			task.applyEnd(e)
		}
		if task.Status != c.want || !same(task.ExitCode, c.code) {
			t.Errorf("%s: %s, exit %v", c.name, task.Status, task.ExitCode)
		}
	}
}

// From an independent review: a failure that comes after a completion, with no exit code.
func TestReviewLateFailureOverridesGenericCompletion(t *testing.T) {
	s := &Session{BackgroundTasks: []BackgroundTask{{ID: "p", Kind: "command", Status: TaskRunning}}}
	s.endTask(TaskEnd{ID: "p", Status: TaskCompleted}, "")
	s.endTask(TaskEnd{ID: "p", Status: TaskFailed}, "")
	if len(s.RecentTasks) != 1 || s.RecentTasks[0].Status != TaskFailed {
		t.Fatalf("late explicit failure hidden: %+v", s.RecentTasks)
	}
}

// From an independent review: a native id used again does not show the last one's output.
func TestReviewReusedNativeIDDoesNotInheritOutput(t *testing.T) {
	r := newRig(t, false)
	id := r.start("background jobs")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "p", ItemID: "old", Kind: "command"}}}
	rt.events <- AdapterEvent{Kind: EventTaskOutput, TaskOutput: &TaskOutput{ID: "p", Text: "old command output\n"}}
	rt.events <- AdapterEvent{Kind: EventTaskEnded, TaskEnd: &TaskEnd{ID: "p", Status: TaskCompleted}}
	r.until(id, "first job ended", func(s *Session) bool { return len(s.RecentTasks) == 1 })
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "p", ItemID: "new", Kind: "command"}}}
	r.until(id, "second job running", func(s *Session) bool { return len(s.BackgroundTasks) == 1 && s.BackgroundTasks[0].ItemID == "new" })
	got, err := r.svc.TaskOutput(r.ctx, id, "p")
	if err != nil || got.Text != "" {
		t.Fatalf("new task inherited old task output: %+v, %v", got, err)
	}
}
