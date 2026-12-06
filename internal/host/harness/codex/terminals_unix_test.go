//go:build unix

package codex

import (
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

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
