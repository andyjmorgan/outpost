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

// TaskOutputSessionKeep bounds the output kept for all of one session's tasks together. Past
// it, the output of the tasks that printed least recently is let go, and they say so.
const TaskOutputSessionKeep = 1 << 20

// Every session.updated carries the whole session, tasks included, to every client watching
// the machine: each task's text is bounded, and so are the recent tasks together.
const (
	commandKeep = 2 << 10
	titleKeep   = 512
	lineKeep    = 512
	cwdKeep     = 1 << 10
	// recentKeep is about how much text the recent tasks may carry between them. The oldest
	// past it are let go, though never the newest.
	recentKeep = 16 << 10
)

// bounded is t with its text cut to what a session carries.
func (t BackgroundTask) bounded() BackgroundTask {
	t.Command, t.Title = clipBytes(t.Command, commandKeep), clipBytes(t.Title, titleKeep)
	t.Output, t.Cwd = clipBytes(t.Output, lineKeep), clipBytes(t.Cwd, cwdKeep)
	return t
}

func (t BackgroundTask) size() int {
	return len(t.ID) + len(t.Title) + len(t.Command) + len(t.Cwd) + len(t.Output) + len(t.ItemID) + 128
}

// setRunning makes tasks (the harness's whole list, ItemIDs resolved) the running ones. A
// command no longer listed is retired as unknown, unless the harness has already said how it
// ended; one it has said ended and still lists is not running again.
func (sess *Session) setRunning(tasks []BackgroundTask) {
	// A native id now naming another task (another item) is a new task: the old one, running or
	// recent, is let go, so one id never stands for two tasks or two logs. The caller drops its
	// output (reused).
	if again := sess.reused(tasks); len(again) > 0 {
		gone := func(t BackgroundTask) bool { return again[t.ID] != "" && t.ItemID != again[t.ID] }
		sess.BackgroundTasks = slices.DeleteFunc(slices.Clone(sess.BackgroundTasks), gone)
		sess.RecentTasks = slices.DeleteFunc(slices.Clone(sess.RecentTasks), gone)
	}
	running := make([]BackgroundTask, 0, len(tasks))
	listed := map[string]bool{}
	for _, t := range tasks {
		if i := sess.recentTask(t.ID, t.ItemID); i >= 0 && sess.RecentTasks[i].Status != TaskUnknown {
			continue
		}
		t.Status, t.EndedAt, t.ExitCode = TaskRunning, nil, nil
		running = append(running, t.bounded())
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

// reused are the ids in tasks that the session holds for a different item: a harness that
// gave a new task an id it used before. Only a known item on both sides tells; the value is the
// new task's item.
func (sess *Session) reused(tasks []BackgroundTask) map[string]string {
	var again map[string]string
	for _, t := range tasks {
		if t.ItemID == "" {
			continue
		}
		for _, list := range [][]BackgroundTask{sess.BackgroundTasks, sess.RecentTasks} {
			for _, old := range list {
				if old.ID == t.ID && old.ItemID != "" && old.ItemID != t.ItemID {
					if again == nil {
						again = map[string]string{}
					}
					again[t.ID] = t.ItemID
				}
			}
		}
	}
	return again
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
	recent = append([]BackgroundTask{t.bounded()}, recent...)
	if len(recent) > recentTaskLimit {
		recent = recent[:recentTaskLimit]
	}
	for total, i := 0, 0; i < len(recent); i++ {
		if total += recent[i].size(); total > recentKeep && i > 0 {
			recent = recent[:i]
			break
		}
	}
	sess.RecentTasks = recent
}

func (sess *Session) recentTask(id, itemID string) int {
	return slices.IndexFunc(sess.RecentTasks, func(r BackgroundTask) bool {
		return r.ID == id && (itemID == "" || r.ItemID == "" || r.ItemID == itemID)
	})
}

// applyEnd takes in the harness's word on how a task ended. A stop stands; otherwise a failure
// outweighs a completion, by a failed status or a non-zero exit code, whichever comes later:
// Claude Code can say a command "completed" (it ran to its end) before it says it failed.
func (t *BackgroundTask) applyEnd(end TaskEnd) {
	switch end.Status {
	case TaskCompleted, TaskFailed, TaskStopped:
		if t.Status == "" || t.Status == TaskRunning || t.Status == TaskUnknown || (t.Status == TaskCompleted && end.Status == TaskFailed) {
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

// alignStart drops a partial first line (when a line starts soon after) and any bytes of a
// character cut in two, from text that was cut at its start.
func alignStart(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 && i < 4096 && i+1 < len(text) {
		return text[i+1:]
	}
	cut := 0
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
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
	chunk := out.Text
	if out.Skipped {
		// Something before this chunk was left out, so it likely starts partway through a line
		// (or a character): start it where a line starts, as keepTail would.
		truncated = true
		chunk = alignStart(chunk)
	}
	text, cut := keepTail(text+chunk, TaskOutputKeep)
	if _, err = s.db.ExecContext(ctx, `INSERT INTO task_output (session_id, task_id, text, truncated, updated) VALUES (?,?,?,?,?)
		ON CONFLICT(session_id, task_id) DO UPDATE SET text=excluded.text, truncated=excluded.truncated, updated=excluded.updated`,
		sessionID, out.ID, text, truncated || cut, time.Now().UnixNano()); err != nil {
		return err
	}
	return s.boundTaskOutput(ctx, sessionID, out.ID)
}

// boundTaskOutput keeps a session's task output within TaskOutputSessionKeep, letting go of
// what the tasks that printed least recently printed (never the one printing now). A task let
// go of keeps its row, empty and truncated, so it says its output is unavailable.
func (s *Store) boundTaskOutput(ctx context.Context, sessionID, current string) error {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(CAST(text AS BLOB))), 0) FROM task_output WHERE session_id=?`, sessionID).Scan(&total); err != nil {
		return err
	}
	if total <= TaskOutputSessionKeep {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, length(CAST(text AS BLOB)) FROM task_output WHERE session_id=? AND task_id<>? AND text<>'' ORDER BY updated`, sessionID, current)
	if err != nil {
		return err
	}
	var drop []string
	for rows.Next() && total > TaskOutputSessionKeep {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		drop, total = append(drop, id), total-n
	}
	rows.Close()
	for _, id := range drop {
		if _, err := s.db.ExecContext(ctx, `UPDATE task_output SET text='', truncated=1 WHERE session_id=? AND task_id=?`, sessionID, id); err != nil {
			return err
		}
	}
	return nil
}

// DropTaskOutput forgets what was kept of the output of tasks by id.
func (s *Store) DropTaskOutput(ctx context.Context, sessionID string, ids []string) error {
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM task_output WHERE session_id=? AND task_id=?`, sessionID, id); err != nil {
			return err
		}
	}
	return nil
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
