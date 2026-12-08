package grok

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// What Grok leaves running beside the conversation: shell commands in the background and
// sub-agents. Both are the session's background tasks while they run, so nothing that would
// end them (a restart for a new permission mode, say) happens without the person knowing.
//
// A command is a task from _x.ai/task_backgrounded to _x.ai/task_completed. Its id is the id of
// the tool call that started it. While it runs Grok sends that call's output so far in
// tool_call_update notifications that name no prompt.
//
// A sub-agent is a session of its own on the same connection. The first update in it names the
// spawn_subagent call that made it (_meta.taskCallId), and subagent_spawned and
// subagent_finished, sent to the session that spawned it, say what it is and how it ended.

// command is a shell command running in the background.
type command struct {
	id, owner string // Grok's task id, and the session that runs it
	task      session.BackgroundTask
	printed   string // what it has printed, as last reported
}

// agent is one sub-agent: one spawn_subagent call.
type agent struct {
	key, parent string // its subagent item, and the sub-agent item that one is under, if any
	id, child   string // Grok's subagent id, and its session's
	owner       string // the session that spawned it
	title, kind string
	model       string
	prompt      string
	result      string
	status      string
	background  bool // it outlives the call, and the turn, that started it
	done        bool
	started     time.Time
	count       int    // tool calls
	turns       int    // as Grok counted them when it finished
	last        string // the tool it used last

	calls map[string]*call
	tools map[string]*acp.Tool
	order []string // its tool calls, in the order they were first seen
	// The message or reasoning it is writing.
	textKey, textKind, text string
}

// spawned is what subagent_spawned says of a sub-agent's session.
type spawned struct {
	ID    string `json:"subagent_id"`
	Child string `json:"child_session_id"`
	Kind  string `json:"subagent_type"`
	Title string `json:"description"`
	Model string
}

// taskID is a background command's id as the session's tasks carry it. Grok's has a line break
// in it, as its tool call ids do.
func taskID(native string) string { return itemKey(native) }

// spawn reports a spawn_subagent call: the sub-agent's item.
func (f *flavour) spawn(s *acp.State, id, parent string, c *call, status, title, prompt string, live bool) {
	a := f.agents[id]
	if a == nil {
		a = &agent{key: itemKey(id), parent: parent, owner: s.SessionID(), status: session.ItemRunning, started: time.Now().UTC(),
			calls: map[string]*call{}, tools: map[string]*acp.Tool{}}
		f.agents[id] = a
	}
	a.title, a.prompt = cmp.Or(title, a.title), cmp.Or(prompt, a.prompt)
	var out struct {
		Type, Output string
		ID           string `json:"subagent_id"`
	}
	_ = json.Unmarshal(c.out, &out)
	switch {
	case a.done:
		// subagent_finished has said how it ended.
	case !live:
		// The turn ended with the call open: a sub-agent in the foreground goes with its turn.
		f.finish(s, a, status, "")
		return
	case status == session.ItemRunning:
	case out.Type == "SubagentCompleted":
		a.id = cmp.Or(a.id, out.ID)
		f.finish(s, a, session.ItemCompleted, out.Output)
		return
	case status == session.ItemCompleted:
		// The call is over and the sub-agent is not: it works on in the background.
		a.background = true
		f.listTasks(s)
	default:
		f.finish(s, a, status, cmp.Or(c.why, c.text))
		return
	}
	f.card(s, a)
}

// card reports a sub-agent's item as it now stands.
func (f *flavour) card(s *acp.State, a *agent) {
	body := object{"title": a.title, "agentType": a.kind, "prompt": clip(a.prompt), "result": clip(a.result),
		"childSessionId": nil, "background": a.background}
	if a.model != "" {
		body["model"] = a.model
	}
	if a.id != "" {
		body["agentId"] = a.id // what task.stop takes
	}
	if a.count > 0 {
		body["toolCount"], body["lastTool"] = a.count, a.last
	}
	if a.turns > 0 {
		body["turnCount"] = a.turns
	}
	raw, _ := json.Marshal(body)
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: a.key, ParentKey: a.parent, Type: "subagent", Status: a.status, Body: raw}})
}

// finish closes a sub-agent and everything open in it: what it was writing, the calls it was
// running and the approvals it was waiting for.
func (f *flavour) finish(s *acp.State, a *agent, status, result string) {
	if a.done {
		return
	}
	a.done, a.status, a.result = true, status, cmp.Or(result, a.result)
	f.finishText(s, a)
	closed := session.ItemInterrupted
	if status == session.ItemCompleted {
		closed = session.ItemFailed // it said it was done and the call never reported a result
	}
	for _, id := range a.order {
		if t := a.tools[id]; t.Status == session.ItemRunning {
			t.Status = closed
			f.tool(s, a.calls, a.key, id, t, nil)
		}
	}
	a.calls, a.tools, a.order = nil, nil, nil
	s.CancelRequests(a.key)
	f.card(s, a)
	f.listTasks(s)
}

// spawnedNote reads subagent_spawned: what the sub-agent in a session is.
func (f *flavour) spawnedNote(s *acp.State, raw json.RawMessage) {
	var p spawned
	if json.Unmarshal(raw, &p) != nil || p.Child == "" {
		return
	}
	f.spawns[p.Child] = p
	if a := f.children[p.Child]; a != nil {
		f.describe(s, a, p)
	}
}

func (f *flavour) describe(s *acp.State, a *agent, p spawned) {
	a.id, a.kind, a.model = cmp.Or(p.ID, a.id), cmp.Or(p.Kind, a.kind), cmp.Or(p.Model, a.model)
	a.title = cmp.Or(a.title, p.Title)
	if !a.done {
		f.card(s, a)
		f.listTasks(s)
	}
}

// finishedNote reads subagent_finished.
func (f *flavour) finishedNote(s *acp.State, raw json.RawMessage) {
	var p struct {
		ID            string `json:"subagent_id"`
		Child         string `json:"child_session_id"`
		Status        string
		Output, Error string
		Calls         int `json:"tool_calls"`
		Turns         int
	}
	_ = json.Unmarshal(raw, &p)
	a := f.children[p.Child]
	if a == nil || a.done {
		return // not one this side placed, or said twice
	}
	a.id, a.count, a.turns = cmp.Or(a.id, p.ID), max(a.count, p.Calls), p.Turns
	status := session.ItemFailed
	switch p.Status {
	case "completed":
		status = session.ItemCompleted
	case "cancelled":
		status = session.ItemInterrupted
	}
	f.finish(s, a, status, cmp.Or(p.Output, p.Error))
}

// ForeignUpdate is given what a sub-agent's session says, and puts it under the sub-agent's
// item. A session that names no call of this session's is not one of its sub-agents: nothing
// of it is shown.
func (f *flavour) ForeignUpdate(s *acp.State, sessionID string, update json.RawMessage) bool {
	var u struct {
		SessionUpdate string
		ToolCallID    string `json:"toolCallId"`
		Content       struct{ Type, Text string }
		Meta          struct {
			Call string `json:"taskCallId"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(update, &u)
	if a := f.agents[u.Meta.Call]; u.SessionUpdate == "user_message_chunk" && a != nil && !a.done {
		// What the sub-agent was asked, under the call that asked it.
		f.children[sessionID], a.child = a, sessionID
		a.prompt = cmp.Or(a.prompt, u.Content.Text)
		f.describe(s, a, f.spawns[sessionID])
		return true
	}
	a := f.children[sessionID]
	if a == nil || a.done {
		return true
	}
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		kind := "assistant_message"
		if u.SessionUpdate == "agent_thought_chunk" {
			kind = "reasoning"
		}
		if u.Content.Type == "text" && u.Content.Text != "" {
			f.write(s, a, kind, u.Content.Text)
		}
	case "tool_call", "tool_call_update":
		if u.ToolCallID == "" || f.taskOutput(s, sessionID, u.ToolCallID, update) {
			break
		}
		f.finishText(s, a)
		t := a.tools[u.ToolCallID]
		if t == nil {
			t = &acp.Tool{Status: session.ItemRunning}
			a.tools[u.ToolCallID] = t
			a.order = append(a.order, u.ToolCallID)
		}
		t.Update(update)
		f.tool(s, a.calls, a.key, u.ToolCallID, t, update)
		if c := a.calls[u.ToolCallID]; !c.hidden && !c.counted {
			c.counted = true
			a.count, a.last = a.count+1, cmp.Or(c.label, c.name, t.Title)
			f.card(s, a)
			f.listTasks(s)
		}
	}
	return true
}

// write adds to the message or reasoning a sub-agent is writing. A long one is cut into items
// that can each be kept.
func (f *flavour) write(s *acp.State, a *agent, kind, delta string) {
	if a.textKind != kind || len(a.text)+len(delta) > textLimit {
		f.finishText(s, a)
	}
	if a.textKey == "" {
		a.textKey, a.textKind = wire.NewUUID(), kind
	}
	a.text += strings.ToValidUTF8(delta, "")
	f.say(s, a, session.ItemRunning)
}

func (f *flavour) finishText(s *acp.State, a *agent) {
	if a.textKey != "" {
		f.say(s, a, session.ItemCompleted)
		a.textKey, a.textKind, a.text = "", "", ""
	}
}

func (f *flavour) say(s *acp.State, a *agent, status string) {
	body, _ := json.Marshal(object{"text": clip(a.text), "streaming": status == session.ItemRunning})
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: a.textKey, ParentKey: a.key, Type: a.textKind, Status: status, Body: body}})
}

// ours reports whether a notification's session is this one or one of its sub-agents'.
func (f *flavour) ours(s *acp.State, sessionID string) bool {
	return sessionID == s.SessionID() || f.children[sessionID] != nil
}

// backgrounded reads _x.ai/task_backgrounded: a command went on running after its call.
func (f *flavour) backgrounded(s *acp.State, owner string, raw json.RawMessage) {
	var p struct {
		Call        string `json:"tool_call_id"`
		ID          string `json:"task_id"`
		Command     string
		Cwd         string
		Description string
	}
	if json.Unmarshal(raw, &p) != nil || p.ID == "" || f.tasks[p.ID] != nil {
		return
	}
	f.tasks[p.ID] = &command{id: p.ID, owner: owner, task: session.BackgroundTask{
		ID: taskID(p.ID), Kind: "command", Title: cmp.Or(p.Description, p.Command), Key: itemKey(cmp.Or(p.Call, p.ID)),
		StartedAt: ptr(time.Now().UTC()), Command: p.Command, Cwd: p.Cwd, CanStop: true}}
	f.taskOrder = append(f.taskOrder, p.ID)
	f.listTasks(s)
}

// taskOutput takes a tool_call_update that carries what a background command has printed so
// far. It reports false for any other update.
func (f *flavour) taskOutput(s *acp.State, owner, call string, update json.RawMessage) bool {
	c := f.tasks[call]
	if c == nil || c.owner != owner {
		return false
	}
	var u struct {
		RawOutput struct{ Output []int }
	}
	if json.Unmarshal(update, &u) == nil && len(u.RawOutput.Output) > 0 {
		raw := make([]byte, len(u.RawOutput.Output))
		for i, b := range u.RawOutput.Output {
			raw[i] = byte(b)
		}
		f.printed(s, c, strings.ToValidUTF8(string(raw), ""))
	}
	return true
}

// printed takes the whole of what a command has printed so far.
func (f *flavour) printed(s *acp.State, c *command, text string) {
	if text == c.printed {
		return // said again as it ended
	}
	c.printed = text
	s.Send(session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: &session.TaskOutput{ID: c.task.ID, Text: text, Replace: true}})
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if last := lines[len(lines)-1]; last != c.task.Output {
		c.task.Output = last
		f.listTasks(s)
	}
}

// completed reads _x.ai/task_completed: how a background command ended.
func (f *flavour) completed(s *acp.State, raw json.RawMessage) {
	var p struct {
		Snapshot struct {
			ID       string `json:"task_id"`
			Output   *string
			ExitCode *int    `json:"exit_code"`
			Signal   *string `json:"signal"`
			Killed   bool    `json:"explicitly_killed"`
			End      *struct {
				Secs int64 `json:"secs_since_epoch"`
			} `json:"end_time"`
		} `json:"task_snapshot"`
	}
	_ = json.Unmarshal(raw, &p)
	snap := p.Snapshot
	c := f.tasks[snap.ID]
	if c == nil {
		return
	}
	if snap.Output != nil && *snap.Output != "" {
		f.printed(s, c, *snap.Output)
	}
	end := &session.TaskEnd{ID: c.task.ID, Key: c.task.Key, Status: session.TaskCompleted, ExitCode: snap.ExitCode}
	switch {
	case snap.Killed || (snap.Signal != nil && *snap.Signal == "killed"):
		end.Status = session.TaskStopped
	case snap.Signal != nil || (snap.ExitCode != nil && *snap.ExitCode != 0):
		end.Status = session.TaskFailed
	}
	if snap.End != nil && snap.End.Secs > 0 {
		end.EndedAt = ptr(time.Unix(snap.End.Secs, 0).UTC())
	}
	s.Send(session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: end})
	f.dropTask(s, snap.ID)
}

func (f *flavour) dropTask(s *acp.State, id string) {
	delete(f.tasks, id)
	f.taskOrder = slices.DeleteFunc(f.taskOrder, func(t string) bool { return t == id })
	f.listTasks(s)
}

// listTasks reports what is running in the background, when that has changed.
func (f *flavour) listTasks(s *acp.State) {
	tasks := []session.BackgroundTask{}
	for _, id := range f.taskOrder {
		tasks = append(tasks, f.tasks[id].task)
	}
	var agents []*agent
	for _, a := range f.agents {
		// One without an id yet cannot be stopped or told apart: it is listed once Grok names it.
		if a.background && !a.done && a.id != "" {
			agents = append(agents, a)
		}
	}
	slices.SortFunc(agents, func(a, b *agent) int { return cmp.Or(a.started.Compare(b.started), cmp.Compare(a.key, b.key)) })
	for _, a := range agents {
		tasks = append(tasks, session.BackgroundTask{ID: a.id, Kind: "subagent", Title: a.title, Key: a.key, StartedAt: ptr(a.started),
			AgentType: a.kind, Tools: a.count, LastTool: a.last, CanStop: true})
	}
	now, _ := json.Marshal(tasks)
	if string(now) == f.listed || (len(tasks) == 0 && f.listed == "") {
		return
	}
	f.listed = string(now)
	s.Send(session.AdapterEvent{Kind: session.EventTasks, Tasks: tasks})
}

// StopTask stops one background command, or one sub-agent, by the id its task or item carries.
func (f *flavour) StopTask(rt *acp.Runtime, id string) error {
	var method string
	var params object
	rt.Do(func(*acp.State) {
		for _, c := range f.tasks {
			if c.task.ID == id {
				method, params = "_x.ai/task/kill", object{"sessionId": c.owner, "taskId": c.id}
			}
		}
		for _, a := range f.agents {
			if a.id == id && !a.done {
				method, params = "_x.ai/subagent/cancel", object{"sessionId": a.owner, "subagentId": a.id}
			}
		}
	})
	if method == "" {
		return errors.New("that task is no longer running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var reply struct {
		Result struct {
			Outcome   json.RawMessage // "killed", or {kind: "cancelled"}
			Cancelled *bool
		}
	}
	if err := rt.Call(ctx, method, params, &reply); err != nil {
		return explain(err)
	}
	// Grok says how the task ended in task_completed or subagent_finished, which is what ends
	// it here. One it no longer knows has ended without either.
	if strings.Contains(string(reply.Result.Outcome), "not_found") {
		rt.Do(func(s *acp.State) { f.lost(s, id) })
		return errors.New("that task is no longer running")
	}
	return nil
}

// lost lets go of a task Grok no longer knows, which it will say nothing more about.
func (f *flavour) lost(s *acp.State, id string) {
	for native, c := range f.tasks {
		if c.task.ID == id {
			f.dropTask(s, native)
		}
	}
	for _, a := range f.agents {
		if a.id == id {
			f.finish(s, a, session.ItemInterrupted, "")
		}
	}
}

func ptr[T any](v T) *T { return &v }
