package session

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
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

// What is kept of output is its end, from a line, and says so when it is not all of it.
func TestRetainedOutputIsBoundedAndHonest(t *testing.T) {
	r := storeRig(t)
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
	r := storeRig(t)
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

// storeRig is a session store on its own, for what needs no harness.
func storeRig(t *testing.T) struct {
	ctx   context.Context
	store *Store
} {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return struct {
		ctx   context.Context
		store *Store
	}{context.Background(), store}
}
