package codex

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A command yielding its terminal to the agent is not the same as finishing it.
// The app-server owns this list, including terminals left running after their turn.
func (rt *runtime) watchTerminals(thread string) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-rt.done:
			return
		case <-tick.C:
		}
		select {
		case <-rt.checkTerminals:
			// A command or turn ended since the last poll.
		default:
			rt.mu.Lock()
			check := len(rt.terminals) > 0 || rt.tr.InTurn()
			rt.mu.Unlock()
			if !check {
				continue
			}
		}
		listed, err := rt.listTerminals(thread)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "method not found") || strings.Contains(err.Error(), "unknown variant") {
				return
			}
			continue
		}
		rt.publishTerminals(listed)
	}
}

type listedTerminal struct{ Command, ItemID, ProcessID, Cwd string }

func (rt *runtime) listTerminals(thread string) ([]listedTerminal, error) {
	var listed []listedTerminal
	cursor := ""
	for {
		params := map[string]any{"threadId": thread}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := rt.call("thread/backgroundTerminals/list", params, 5*time.Second)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data       []listedTerminal
			NextCursor string
		}
		if err := json.Unmarshal(res.Result, &page); err != nil {
			return nil, err
		}
		listed = append(listed, page.Data...)
		if page.NextCursor == "" {
			return listed, nil
		}
		if cursor == page.NextCursor {
			return nil, errors.New("Codex repeated its terminal list cursor")
		}
		cursor = page.NextCursor
	}
}

// publishTerminals passes on the terminals Codex listed, then what each printed since the last
// poll. All of it is one step under rt.mu, so a terminal is known to the session before any of
// its output (output for a task the session doesn't list is dropped), and its end, from the
// reader, can't come between.
func (rt *runtime) publishTerminals(listed []listedTerminal) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var tasks []session.BackgroundTask
	for _, t := range listed {
		if t.ProcessID == "" {
			continue
		}
		now := time.Now().UTC()
		task := session.BackgroundTask{ID: t.ProcessID, Key: t.ItemID, Title: t.Command, Kind: "command", StartedAt: &now,
			Command: t.Command, Cwd: t.Cwd, CanStop: true}
		if rt.terminalOf == nil {
			rt.terminalOf = map[string]string{}
		}
		if _, ok := rt.terminalOf[t.ItemID]; !ok {
			rt.tr.WatchOutput(t.ItemID)
		}
		rt.terminalOf[t.ItemID] = t.ProcessID
		for _, prev := range rt.terminals {
			if prev.ID == task.ID {
				task.StartedAt = prev.StartedAt
				break
			}
		}
		if b := rt.tr.text[t.ItemID]; b != nil {
			line := strings.TrimSpace(b.String())
			if i := strings.LastIndexByte(line, '\n'); i >= 0 {
				line = line[i+1:]
			}
			if len(line) > 512 {
				line = line[:512]
			}
			task.Output = line
		}
		tasks = append(tasks, task)
	}
	if !slices.Equal(tasks, rt.terminals) {
		rt.out.Send(session.AdapterEvent{Kind: session.EventTasks, Tasks: slices.Clone(tasks)})
	}
	rt.terminals = tasks
	for _, t := range tasks {
		if out := rt.terminalOutput(t.ID, t.Key, false); out != nil {
			rt.out.Send(*out)
		}
	}
}

func (rt *runtime) StopTask(id string) error {
	rt.mu.Lock()
	thread := rt.tr.ThreadID()
	i := slices.IndexFunc(rt.terminals, func(task session.BackgroundTask) bool { return task.ID == id })
	var item string
	if i >= 0 {
		item = rt.terminals[i].Key
		if rt.stopping == nil {
			rt.stopping = map[string]bool{}
		}
		rt.stopping[id] = true
	}
	rt.mu.Unlock()
	if i < 0 {
		return errors.New("this background terminal is no longer running")
	}
	res, err := rt.call("thread/backgroundTerminals/terminate", map[string]string{"threadId": thread, "processId": id}, 30*time.Second)
	if err != nil {
		rt.mu.Lock()
		delete(rt.stopping, id)
		rt.mu.Unlock()
		return err
	}
	var done struct {
		Terminated *bool `json:"terminated"`
	}
	_ = json.Unmarshal(res.Result, &done)
	if done.Terminated == nil || *done.Terminated {
		// Stopped on request: that is how it ended, whatever its exit code says.
		rt.mu.Lock()
		rt.terminalEnd(id, item, session.TaskStopped, nil, nil)
		rt.mu.Unlock()
	}
	rt.refreshTerminals()
	return nil
}

// terminalEnded passes on how a background terminal ended, when ev (an item event) is its
// command's final word: the last of its output, then the end. A command that completes without
// an exit code may only have handed its terminal back, and says nothing. It returns what it
// sent.
func (rt *runtime) terminalEnded(ev session.AdapterEvent) []session.AdapterEvent {
	if ev.Kind != session.EventItem || ev.Item == nil || ev.Item.ParentKey != "" || ev.Item.Type != "command" {
		return nil
	}
	var body struct {
		ExitCode *int `json:"exitCode"`
	}
	_ = json.Unmarshal(ev.Item.Body, &body)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	id := rt.terminalOf[ev.Item.Key]
	if id == "" {
		return nil
	}
	status := ""
	switch {
	case rt.stopping[id] && (ev.Item.Status == session.ItemCompleted || ev.Item.Status == session.ItemFailed || ev.Item.Status == session.ItemInterrupted):
		status = session.TaskStopped
	case ev.Item.Status == session.ItemFailed:
		status = session.TaskFailed
	case ev.Item.Status == session.ItemCompleted && body.ExitCode != nil:
		status = session.TaskCompleted // a non-zero code makes it a failure, where it is recorded
	}
	// The completed item has its output. Codex's aggregate is all of it, including what it
	// returned to the agent when the terminal was handed back and never streamed, so it
	// replaces what was passed on; without one it is the streamed text, of which only what
	// wasn't passed on yet is new. Either way the streamed text starts again from nothing.
	key := id + "\x00" + ev.Item.Key
	var latest *session.TaskOutput
	if text, whole, ok := rt.tr.EndedOutput(ev.Item.Key); ok {
		if !whole {
			text = text[min(rt.outputAt[key], len(text)):]
		}
		skipped := len(text) > session.TaskOutputKeep
		if skipped {
			text = text[len(text)-session.TaskOutputKeep:]
		}
		if whole || text != "" || skipped {
			latest = &session.TaskOutput{ID: id, Text: text, Skipped: skipped, Replace: whole}
		}
		delete(rt.outputAt, key)
	}
	if status == "" {
		// Only handed back: the terminal runs on, and the item may complete again.
		rt.tr.WatchOutput(ev.Item.Key)
		if latest != nil && !rt.outputDone[key] {
			rt.out.Send(session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: latest})
			return []session.AdapterEvent{{Kind: session.EventTaskOutput, TaskOutput: latest}}
		}
		return nil
	}
	return rt.terminalEnd(id, ev.Item.Key, status, body.ExitCode, latest)
}

// terminalEnd passes on the last of a terminal's output and the word that it ended, once, and
// returns what it sent. An end with nothing to show for it (a stop Codex acknowledged before
// the command's own last word) may be followed by one that has its exit code or output; the
// session keeps the stop. It is sent with rt.mu held, as a poll's output is, so nothing a poll
// read goes out after the end. Called with rt.mu held.
func (rt *runtime) terminalEnd(id, item, status string, code *int, final *session.TaskOutput) []session.AdapterEvent {
	key, evidence := id+"\x00"+item, code != nil || final != nil
	if seen, ok := rt.ended[key]; ok && (seen || !evidence) {
		return nil
	}
	if rt.ended == nil {
		rt.ended = map[string]bool{}
	}
	rt.ended[key] = evidence
	var out []session.AdapterEvent
	if o := rt.terminalOutput(id, item, true); final != nil {
		out = append(out, session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: final})
	} else if o != nil {
		out = append(out, *o)
	}
	out = append(out, session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: &session.TaskEnd{ID: id, Key: item, Status: status, ExitCode: code}})
	for _, e := range out {
		rt.out.Send(e)
	}
	return out
}

// terminalOutput is what a terminal's command printed since it was last passed on, at most
// TaskOutputKeep of it, from the output Codex streamed for its item. Called with rt.mu held.
func (rt *runtime) terminalOutput(id, item string, final bool) *session.AdapterEvent {
	b := rt.tr.text[item]
	if b == nil || rt.outputDone[id+"\x00"+item] {
		return nil
	}
	if rt.outputAt == nil {
		rt.outputAt, rt.outputDone = map[string]int{}, map[string]bool{}
	}
	from, skipped := rt.outputAt[id+"\x00"+item], false
	all := b.String()
	if len(all)-from > session.TaskOutputKeep {
		from, skipped = len(all)-session.TaskOutputKeep, true
	}
	rt.outputAt[id+"\x00"+item] = len(all)
	if final {
		delete(rt.outputAt, id+"\x00"+item)
		rt.outputDone[id+"\x00"+item] = true
	}
	if from >= len(all) {
		return nil
	}
	return &session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: &session.TaskOutput{ID: id, Text: all[from:], Skipped: skipped}}
}

func (rt *runtime) refreshTerminals() {
	select {
	case rt.checkTerminals <- struct{}{}:
	default:
	}
}
