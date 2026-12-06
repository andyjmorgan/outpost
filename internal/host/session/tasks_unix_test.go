//go:build unix

package session

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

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
