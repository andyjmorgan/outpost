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
	var early []session.AdapterEvent // its command's item completed before it was first listed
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
			if ev, ok := rt.unlisted[t.ItemID]; ok {
				delete(rt.unlisted, t.ItemID)
				early = append(early, ev)
			}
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
	for _, ev := range early {
		rt.terminalEndedLocked(ev)
	}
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
		rt.askStop(id)
	}
	rt.mu.Unlock()
	if i < 0 {
		return errors.New("this background terminal is no longer running")
	}
	res, err := rt.call("thread/backgroundTerminals/terminate", map[string]string{"threadId": thread, "processId": id}, 30*time.Second)
	var done struct {
		Terminated *bool `json:"terminated"`
	}
	if err == nil {
		_ = json.Unmarshal(res.Result, &done)
	}
	stopped := err == nil && (done.Terminated == nil || *done.Terminated)
	rt.stopAnswered(id, item, stopped)
	rt.refreshTerminals()
	if err != nil {
		return err
	}
	if !stopped {
		return errors.New("Codex did not stop this terminal")
	}
	return nil
}

func (rt *runtime) askStop(id string) {
	if rt.stopping == nil {
		rt.stopping, rt.stopped, rt.held = map[string]bool{}, map[string]bool{}, map[string]session.AdapterEvent{}
	}
	rt.stopping[id] = true
}

// stopAnswered takes in Codex's answer to a stop, and the command's last word if it came while
// Codex was being asked.
func (rt *runtime) stopAnswered(id, item string, stopped bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	delete(rt.stopping, id)
	held, wasHeld := rt.held[id]
	delete(rt.held, id)
	if stopped {
		// Stopped on request: that is how it ended, whatever its exit code says, and a last
		// word that came while Codex was asked brings its code and output to the stop.
		rt.stopped[id] = true
		if wasHeld {
			rt.terminalEndedLocked(held)
		}
		rt.terminalEnd(id, item, session.TaskStopped, nil, nil)
	} else if wasHeld {
		// Not stopped (it had already ended, or Codex refused): how it ends is its own.
		rt.terminalEndedLocked(held)
	}
}

// terminalEnded passes on how a background terminal ended, when ev (an item event) is its
// command's final word: the last of its output, then the end. A command that completes without
// an exit code may only have handed its terminal back, and says nothing. It returns what it
// sent.
func (rt *runtime) terminalEnded(ev session.AdapterEvent) []session.AdapterEvent {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.terminalEndedLocked(ev)
}

// unlistedKeep is how many command completions are kept for terminals not yet listed.
const unlistedKeep = 32

func (rt *runtime) terminalEndedLocked(ev session.AdapterEvent) []session.AdapterEvent {
	if ev.Kind != session.EventItem || ev.Item == nil || ev.Item.ParentKey != "" || ev.Item.Type != "command" {
		return nil
	}
	var body struct {
		ExitCode  *int    `json:"exitCode"`
		Output    *string `json:"output"`
		Truncated bool    `json:"outputTruncated"`
	}
	_ = json.Unmarshal(ev.Item.Body, &body)
	id := rt.terminalOf[ev.Item.Key]
	if id == "" {
		if ev.Item.Status != session.ItemRunning {
			// Perhaps a terminal's, completing before a poll first lists it: kept for that.
			if rt.unlisted == nil {
				rt.unlisted = map[string]session.AdapterEvent{}
			}
			rt.unlisted[ev.Item.Key] = ev
			rt.unlistedOrder = append(rt.unlistedOrder, ev.Item.Key)
			for len(rt.unlistedOrder) > unlistedKeep {
				delete(rt.unlisted, rt.unlistedOrder[0])
				rt.unlistedOrder = rt.unlistedOrder[1:]
			}
		}
		return nil
	}
	status := ""
	switch {
	case rt.stopped[id] && (ev.Item.Status == session.ItemCompleted || ev.Item.Status == session.ItemFailed || ev.Item.Status == session.ItemInterrupted):
		status = session.TaskStopped
	case ev.Item.Status == session.ItemFailed:
		status = session.TaskFailed
	case ev.Item.Status == session.ItemCompleted && body.ExitCode != nil:
		status = session.TaskCompleted // a non-zero code makes it a failure, where it is recorded
	}
	if status != "" && rt.stopping[id] {
		// Asked to stop and not yet told whether it did: whether this end is the stop's waits
		// for Codex's answer.
		rt.held[id] = ev
		return nil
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
	} else if ev.Item.Status != session.ItemRunning && body.Output != nil {
		// Not watched (its item completed before it was listed as a terminal's): its card's
		// output, which the item completing made the only copy of what came before. Anything
		// streamed since is new.
		latest = &session.TaskOutput{ID: id, Text: *body.Output, Skipped: body.Truncated, Replace: true}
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

// terminalEnd passes on the last of a terminal's output and the word that it ended, and returns
// what it sent. A later end is passed on only for what it adds: a stop Codex acknowledged
// before the command's own last word is followed by that word's output and exit code, each
// once; the session keeps the stop. It is sent with rt.mu held, as a poll's output is, so nothing a poll
// read goes out after the end. Called with rt.mu held.
func (rt *runtime) terminalEnd(id, item, status string, code *int, final *session.TaskOutput) []session.AdapterEvent {
	key := id + "\x00" + item
	seen, again := rt.ended[key]
	var out []session.AdapterEvent
	switch {
	case !again:
		if o := rt.terminalOutput(id, item, true); final != nil {
			out = append(out, session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: final})
		} else if o != nil {
			out = append(out, *o)
		}
	case final != nil && !seen.output:
		out = append(out, session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: final})
	case code != nil && !seen.code:
		// Only what is new: the exit code, with the end already passed on.
	default:
		return nil
	}
	if rt.ended == nil {
		rt.ended = map[string]endedTerminal{}
	}
	rt.ended[key] = endedTerminal{code: seen.code || code != nil, output: seen.output || final != nil}
	out = append(out, session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: &session.TaskEnd{ID: id, Key: item, Status: status, ExitCode: code}})
	for _, e := range out {
		rt.out.Send(e)
	}
	return out
}

// endedTerminal is what a terminal's end has passed on: its exit code, and its whole output.
type endedTerminal struct{ code, output bool }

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
