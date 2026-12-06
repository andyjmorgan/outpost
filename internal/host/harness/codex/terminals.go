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
		tasks, outputs, err := rt.listTerminals(thread)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "method not found") || strings.Contains(err.Error(), "unknown variant") {
				return
			}
			continue
		}
		for _, out := range outputs {
			rt.out.Send(out)
		}
		rt.mu.Lock()
		changed := !slices.Equal(tasks, rt.terminals)
		rt.terminals = tasks
		rt.mu.Unlock()
		if changed {
			rt.out.Send(session.AdapterEvent{Kind: session.EventTasks, Tasks: slices.Clone(tasks)})
		}
	}
}

func (rt *runtime) listTerminals(thread string) ([]session.BackgroundTask, []session.AdapterEvent, error) {
	var tasks []session.BackgroundTask
	var outputs []session.AdapterEvent
	cursor := ""
	for {
		params := map[string]any{"threadId": thread}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := rt.call("thread/backgroundTerminals/list", params, 5*time.Second)
		if err != nil {
			return nil, nil, err
		}
		var page struct {
			Data       []struct{ Command, ItemID, ProcessID, Cwd string }
			NextCursor string
		}
		if err := json.Unmarshal(res.Result, &page); err != nil {
			return nil, nil, err
		}
		rt.mu.Lock()
		for _, t := range page.Data {
			if t.ProcessID == "" {
				continue
			}
			now := time.Now().UTC()
			task := session.BackgroundTask{ID: t.ProcessID, Key: t.ItemID, Title: t.Command, Kind: "command", StartedAt: &now,
				Command: t.Command, Cwd: t.Cwd, CanStop: true}
			if rt.terminalOf == nil {
				rt.terminalOf = map[string]string{}
			}
			rt.terminalOf[t.ItemID] = t.ProcessID
			if out := rt.terminalOutput(t.ProcessID, t.ItemID, false); out != nil {
				outputs = append(outputs, *out)
			}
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
		rt.mu.Unlock()
		if page.NextCursor == "" {
			return tasks, outputs, nil
		}
		if cursor == page.NextCursor {
			return nil, nil, errors.New("Codex repeated its terminal list cursor")
		}
		cursor = page.NextCursor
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
		for _, e := range rt.terminalEnd(id, item, session.TaskStopped, nil, nil) {
			rt.out.Send(e)
		}
	}
	rt.refreshTerminals()
	return nil
}

// terminalEnded is how a background terminal ended, when ev (an item event) is its command's
// final word: the last of its output, then the end. A command that completes without an exit
// code may only have handed its terminal back, and says nothing.
func (rt *runtime) terminalEnded(ev session.AdapterEvent) []session.AdapterEvent {
	if ev.Kind != session.EventItem || ev.Item == nil || ev.Item.ParentKey != "" || ev.Item.Type != "command" {
		return nil
	}
	var body struct {
		ExitCode  *int    `json:"exitCode"`
		Output    *string `json:"output"`
		Truncated bool    `json:"outputTruncated"`
	}
	_ = json.Unmarshal(ev.Item.Body, &body)
	rt.mu.Lock()
	id := rt.terminalOf[ev.Item.Key]
	stopping := rt.stopping[id]
	rt.mu.Unlock()
	if id == "" {
		return nil
	}
	status := ""
	switch {
	case stopping && (ev.Item.Status == session.ItemCompleted || ev.Item.Status == session.ItemFailed || ev.Item.Status == session.ItemInterrupted):
		status = session.TaskStopped
	case ev.Item.Status == session.ItemFailed:
		status = session.TaskFailed
	case ev.Item.Status == session.ItemCompleted && body.ExitCode != nil:
		status = session.TaskCompleted // a non-zero code makes it a failure, where it is recorded
	}
	if status == "" {
		return nil
	}
	if ev.Item.Status == session.ItemRunning || body.Output == nil {
		return rt.terminalEnd(id, ev.Item.Key, status, body.ExitCode, nil)
	}
	// The completed item has all of its output Codex kept, including what it returned to the
	// agent before the terminal was handed back and never streamed.
	final := &session.TaskOutput{ID: id, Text: *body.Output, Skipped: body.Truncated, Replace: true}
	return rt.terminalEnd(id, ev.Item.Key, status, body.ExitCode, final)
}

// terminalEnd is the last of a terminal's output and the word that it ended, once.
func (rt *runtime) terminalEnd(id, item, status string, code *int, final *session.TaskOutput) []session.AdapterEvent {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.ended[id+"\x00"+item] {
		return nil
	}
	if rt.ended == nil {
		rt.ended = map[string]bool{}
	}
	rt.ended[id+"\x00"+item] = true
	var out []session.AdapterEvent
	if o := rt.terminalOutput(id, item, true); final != nil {
		out = append(out, session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: final})
	} else if o != nil {
		out = append(out, *o)
	}
	return append(out, session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: &session.TaskEnd{ID: id, Key: item, Status: status, ExitCode: code}})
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
