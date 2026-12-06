package session

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Background tasks: what a session's harness left running beside the conversation, and the
// commands among them that have since ended. The harness's list says what is running; only its
// own word (EventTaskEnded) says how one ended. A command that drops off the list without that
// is kept as TaskUnknown, never as completed.

// recentTaskLimit is how many ended commands a session keeps, with their output.
const recentTaskLimit = 12

// TaskOutputKeep is how much of a command's output is kept: its end, from a line start.
const TaskOutputKeep = 128 << 10

// commandKeep bounds a command line carried in the session, which every client watching the
// machine's sessions is sent.
const commandKeep = 4 << 10

// setRunning makes tasks (the harness's whole list, ItemIDs resolved) the running ones. A
// command no longer listed is retired as unknown, unless the harness has already said how it
// ended; one it has said ended and still lists is not running again.
func (sess *Session) setRunning(tasks []BackgroundTask) {
	running := make([]BackgroundTask, 0, len(tasks))
	listed := map[string]bool{}
	for _, t := range tasks {
		if i := sess.recentTask(t.ID, t.ItemID); i >= 0 && sess.RecentTasks[i].Status != TaskUnknown {
			continue
		}
		t.Status, t.EndedAt, t.ExitCode = TaskRunning, nil, nil
		t.Command = clipBytes(t.Command, commandKeep)
		running = append(running, t)
		listed[t.ID] = true
	}
	for _, t := range sess.BackgroundTasks {
		if !listed[t.ID] {
			sess.retire(t, nil)
		}
	}
	// One that went unknown and is listed again was only missed: it is running.
	sess.RecentTasks = slices.DeleteFunc(sess.RecentTasks, func(r BackgroundTask) bool {
		return listed[r.ID] && r.Status == TaskUnknown
	})
	sess.BackgroundTasks = running
}

// endTask records the harness's word that a task ended, on the running task or the recent one
// it already became. It reports whether anything changed.
func (sess *Session) endTask(end TaskEnd, itemID string) bool {
	for i, t := range sess.BackgroundTasks {
		if t.ID == end.ID && (itemID == "" || t.ItemID == "" || t.ItemID == itemID) {
			sess.BackgroundTasks = slices.Delete(slices.Clone(sess.BackgroundTasks), i, i+1)
			sess.retire(t, &end)
			return true
		}
	}
	if i := sess.recentTask(end.ID, itemID); i >= 0 {
		before := sess.RecentTasks[i]
		after := before
		after.applyEnd(end)
		if before.Status == after.Status && same(before.ExitCode, after.ExitCode) && same(before.EndedAt, after.EndedAt) {
			return false
		}
		sess.RecentTasks = slices.Clone(sess.RecentTasks)
		sess.RecentTasks[i] = after
		return true
	}
	return false
}

// retireAll ends every running task without evidence: the process that ran them is gone.
func (sess *Session) retireAll() {
	for _, t := range sess.BackgroundTasks {
		sess.retire(t, nil)
	}
	sess.BackgroundTasks = []BackgroundTask{}
}

// retire moves a task that is no longer running to the front of RecentTasks. Sub-agents are
// not kept: their card in the conversation is their record.
func (sess *Session) retire(t BackgroundTask, end *TaskEnd) {
	if t.Kind == "subagent" {
		return
	}
	t.Status, t.CanStop = TaskUnknown, false
	recent := slices.Clone(sess.RecentTasks)
	if i := sess.recentTask(t.ID, t.ItemID); i >= 0 {
		prev := recent[i]
		recent = slices.Delete(recent, i, i+1)
		t.Status, t.ExitCode, t.EndedAt = prev.Status, prev.ExitCode, prev.EndedAt
	}
	if end != nil {
		t.applyEnd(*end)
	}
	recent = append([]BackgroundTask{t}, recent...)
	if len(recent) > recentTaskLimit {
		recent = recent[:recentTaskLimit]
	}
	sess.RecentTasks = recent
}

func (sess *Session) recentTask(id, itemID string) int {
	return slices.IndexFunc(sess.RecentTasks, func(r BackgroundTask) bool {
		return r.ID == id && (itemID == "" || r.ItemID == "" || r.ItemID == itemID)
	})
}

// applyEnd takes in the harness's word on how a task ended. The first outcome stands, except
// that a completion with a non-zero exit code is a failure: Claude Code says a command that
// ran to its end "completed", and gives its exit code only afterwards.
func (t *BackgroundTask) applyEnd(end TaskEnd) {
	switch end.Status {
	case TaskCompleted, TaskFailed, TaskStopped:
		if t.Status == "" || t.Status == TaskRunning || t.Status == TaskUnknown {
			t.Status = end.Status
		}
	}
	if end.ExitCode != nil && t.ExitCode == nil {
		t.ExitCode = ptr(*end.ExitCode)
	}
	if t.Status == TaskCompleted && t.ExitCode != nil && *t.ExitCode != 0 {
		t.Status = TaskFailed
	}
	if end.EndedAt != nil && t.EndedAt == nil && t.Status != TaskUnknown {
		t.EndedAt = ptr(end.EndedAt.UTC())
	}
}

// keptTasks are the ids whose output a session keeps.
func (sess *Session) keptTasks() []string {
	ids := make([]string, 0, len(sess.BackgroundTasks)+len(sess.RecentTasks))
	for _, t := range sess.BackgroundTasks {
		ids = append(ids, t.ID)
	}
	for _, t := range sess.RecentTasks {
		ids = append(ids, t.ID)
	}
	return ids
}

func (sess *Session) hasTask(id string) bool {
	return slices.ContainsFunc(sess.BackgroundTasks, func(t BackgroundTask) bool { return t.ID == id }) ||
		slices.ContainsFunc(sess.RecentTasks, func(t BackgroundTask) bool { return t.ID == id })
}

// taskStates says which tasks a session lists and how each stands, to tell news from progress.
func taskStates(sess *Session) string {
	var b strings.Builder
	for _, list := range [][]BackgroundTask{sess.BackgroundTasks, sess.RecentTasks} {
		for _, t := range list {
			b.WriteString(t.ID + "\x00" + t.Status + "\x00")
			if t.ExitCode != nil {
				b.WriteString(strconv.Itoa(*t.ExitCode))
			}
			b.WriteString("\x01")
		}
		b.WriteString("\x02")
	}
	return b.String()
}

func same[T comparable](a, b *T) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// keepTail is the end of text within limit bytes, starting at a line when one starts in it,
// and whether anything was dropped.
func keepTail(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	cut := len(text) - limit
	if i := strings.IndexByte(text[cut:], '\n'); i >= 0 && cut+i+1 < len(text) {
		cut += i + 1
	}
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:], true
}

// ---- retained output ----

// TaskOutputPage is what is kept of a background command's output.
type TaskOutputPage struct {
	Text string
	// Truncated: this is not all it printed. Earlier output was dropped, by Outpost to keep
	// within TaskOutputKeep or by the harness before Outpost saw it.
	Truncated bool
	Status    string
}

// AppendTaskOutput adds what a command printed to what is kept of it.
func (s *Store) AppendTaskOutput(ctx context.Context, sessionID string, out TaskOutput) error {
	var text string
	var truncated bool
	err := s.db.QueryRowContext(ctx, `SELECT text, truncated FROM task_output WHERE session_id=? AND task_id=?`, sessionID, out.ID).Scan(&text, &truncated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if out.Replace {
		text, truncated = "", false
	}
	if out.Skipped {
		truncated = true
	}
	text, cut := keepTail(text+out.Text, TaskOutputKeep)
	_, err = s.db.ExecContext(ctx, `INSERT INTO task_output (session_id, task_id, text, truncated) VALUES (?,?,?,?)
		ON CONFLICT(session_id, task_id) DO UPDATE SET text=excluded.text, truncated=excluded.truncated`, sessionID, out.ID, text, truncated || cut)
	return err
}

// TaskOutput is what is kept of a command's output: empty when nothing was.
func (s *Store) TaskOutput(ctx context.Context, sessionID, taskID string) (TaskOutputPage, error) {
	var p TaskOutputPage
	err := s.db.QueryRowContext(ctx, `SELECT text, truncated FROM task_output WHERE session_id=? AND task_id=?`, sessionID, taskID).Scan(&p.Text, &p.Truncated)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}

// TaskOutput is the kept output of one of a session's background commands, running or recent.
func (s *Service) TaskOutput(ctx context.Context, sessionID, taskID string) (TaskOutputPage, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return TaskOutputPage{}, err
	}
	if sess == nil {
		return TaskOutputPage{}, errf("not_found", "no such session")
	}
	var task *BackgroundTask
	for _, list := range [][]BackgroundTask{sess.BackgroundTasks, sess.RecentTasks} {
		if i := slices.IndexFunc(list, func(t BackgroundTask) bool { return t.ID == taskID }); i >= 0 {
			task = &list[i]
			break
		}
	}
	if task == nil {
		return TaskOutputPage{}, errf("not_found", "no such background task in this session")
	}
	p, err := s.store.TaskOutput(ctx, sessionID, taskID)
	p.Status = cmp.Or(task.Status, TaskRunning)
	return p, err
}

func (s *Service) noteTaskEnd(sess *Session, end TaskEnd, itemID string, now time.Time) bool {
	if end.EndedAt == nil {
		end.EndedAt = &now
	}
	return sess.endTask(end, itemID)
}
