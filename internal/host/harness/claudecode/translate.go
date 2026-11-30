// Package claudecode drives Claude Code: the `claude` CLI in stream-json mode, one process per
// open session, JSON lines on stdin and stdout (docs/contract.md, section 6a). This file is the
// translation between the CLI's own messages and the session contract, with no I/O in it.
package claudecode

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// maxOutput is how much of a tool's output an item keeps: the tail, since that is where a
// command says how it ended.
const maxOutput = 64 << 10

// Translator holds what must be remembered between lines of one CLI process.
type Translator struct {
	// OnUnknown is told about a line or tool shape this code does not know (the shape flywheel).
	OnUnknown func(where string, raw json.RawMessage)
	// OnRateLimit is given each rate_limit_event line (the account's limits, during a turn).
	OnRateLimit func(raw json.RawMessage)

	inTurn       bool
	interrupting bool
	messages     map[string]*message // by API message id
	tools        map[string]*tool    // by tool_use id
	requests     map[string]*request // by control request id
	tasks        []session.BackgroundTask
	seq          int
	// A sub-agent is a task with a life of its own: it can outlast the tool call that started
	// it (run in the background), so its card follows the task and not the call.
	taskOpen map[string]bool  // tool_use ids whose task has started and not ended
	detached map[string]*tool // sub-agents whose tool call returned while the task ran on
	strays   []session.AdapterEvent
	unknowns map[string]int
}

type message struct {
	blocks []*block
}

type block struct {
	index int
	kind  string // text | thinking
	text  strings.Builder
	final bool
}

type tool struct {
	id, name, parent string
	kind             string
	body             map[string]any
}

type request struct {
	tool        string
	input       json.RawMessage
	suggestions json.RawMessage
	questions   []session.Question
}

// Result is what one line of output amounts to.
type Result struct {
	Events []session.AdapterEvent
	// Replies are lines to write back to the CLI at once.
	Replies []any
	// Control is set when the line answered one of our control requests.
	Control *ControlResponse
}

// ControlResponse is the CLI's answer to a control request we sent.
type ControlResponse struct {
	RequestID string
	OK        bool
	Error     string
	Body      json.RawMessage
}

func NewTranslator() *Translator {
	return &Translator{messages: map[string]*message{}, tools: map[string]*tool{}, requests: map[string]*request{}}
}

// InTurn reports whether the CLI is working on a turn.
func (t *Translator) InTurn() bool { return t.inTurn }

// EndTurn ends the turn from our side: the CLI was interrupted and said nothing more.
func (t *Translator) EndTurn(status string) session.AdapterEvent {
	t.inTurn, t.interrupting = false, false
	t.messages = map[string]*message{}
	t.requests = map[string]*request{}
	t.tools = map[string]*tool{}
	return session.AdapterEvent{Kind: session.EventTurnEnded, Status: status}
}

// Interrupting marks that the user asked to stop, so the result that follows is an interrupt
// and not a failure.
func (t *Translator) Interrupting() { t.interrupting = true }

type line struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	UUID            string          `json:"uuid"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	IsReplay        bool            `json:"isReplay"`
	APIMessageID    string          `json:"api_message_id"`
	Model           string          `json:"model"`
	Message         json.RawMessage `json:"message"`
	Event           json.RawMessage `json:"event"`
	ToolUseResult   json.RawMessage `json:"tool_use_result"`
	RequestID       string          `json:"request_id"`
	Request         json.RawMessage `json:"request"`
	Response        json.RawMessage `json:"response"`
	Tasks           json.RawMessage `json:"tasks"`
	TaskID          string          `json:"task_id"`
	ToolUseID       string          `json:"tool_use_id"`
	Status          string          `json:"status"`

	// result
	IsError        bool            `json:"is_error"`
	ResultText     json.RawMessage `json:"result"`
	APIErrorStatus *int            `json:"api_error_status"`
	Usage          *struct {
		Input      int64 `json:"input_tokens"`
		Output     int64 `json:"output_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// System subtypes that carry nothing the contract shows.
var quietSystem = map[string]bool{
	"thinking_tokens": true, "status": true, "api_retry": true, "hook_started": true, "hook_progress": true,
	"hook_response": true, "local_command_output": true, "files_persisted": true, "vcs_state_changed": true,
	"code_change_published": true, "session_state_changed": true, "session_title_changed": true,
	"task_summary": true, "post_turn_summary": true, "permission_check_status": true, "ui_panes": true,
	"task_progress": true, "task_started": true, "task_updated": true, "commands_changed": true,
}

// Top-level types that carry nothing the contract shows (rate limits are read elsewhere).
var quietTypes = map[string]bool{"rate_limit_event": true, "keep_alive": true, "tool_progress": true, "command_lifecycle": true}

// Line translates one line of the CLI's stdout.
func (t *Translator) Line(raw []byte) (res Result) {
	var l line
	if json.Unmarshal(raw, &l) != nil || l.Type == "" {
		return Result{}
	}
	defer func() {
		res.Events = append(res.Events, t.strays...)
		t.strays = nil
	}()
	emit := func(e session.AdapterEvent) { res.Events = append(res.Events, e) }
	working := func() {
		if !t.inTurn {
			t.inTurn = true
			emit(session.AdapterEvent{Kind: session.EventTurnStarted})
		}
	}
	parent := ""
	if l.ParentToolUseID != nil && *l.ParentToolUseID != "" {
		parent = "tool:" + *l.ParentToolUseID
	}

	switch l.Type {
	case "system":
		switch {
		case l.Subtype == "init":
			e := session.AdapterEvent{Kind: session.EventMeta}
			if l.SessionID != "" {
				e.NativeSessionID = &l.SessionID
			}
			if l.Model != "" {
				e.Model = &l.Model
			}
			emit(e)
		case l.Subtype == "background_tasks_changed":
			var tasks []struct {
				ID          string `json:"task_id"`
				Type        string `json:"task_type"`
				Description string `json:"description"`
			}
			_ = json.Unmarshal(l.Tasks, &tasks)
			t.tasks = t.tasks[:0]
			for _, task := range tasks {
				kind := "command"
				if task.Type == "local_agent" {
					kind = "subagent"
				}
				t.tasks = append(t.tasks, session.BackgroundTask{ID: task.ID, Kind: kind, Title: task.Description})
			}
			emit(session.AdapterEvent{Kind: session.EventTasks, Tasks: append([]session.BackgroundTask(nil), t.tasks...)})
		case l.Subtype == "task_started":
			if tl := t.tools[l.ToolUseID]; tl != nil && tl.kind == "subagent" {
				if t.taskOpen == nil {
					t.taskOpen = map[string]bool{}
				}
				t.taskOpen[l.ToolUseID] = true
			}
		case l.Subtype == "task_notification":
			// A sub-agent's task ended. If its tool call had already returned (it was running in
			// the background), this is when its card stops saying it is working.
			delete(t.taskOpen, l.ToolUseID)
			if tl := t.detached[l.ToolUseID]; tl != nil {
				delete(t.detached, l.ToolUseID)
				tl.body["background"] = false
				status := session.ItemCompleted
				switch l.Status {
				case "failed":
					status = session.ItemFailed
				case "stopped", "killed", "cancelled":
					status = session.ItemInterrupted
				}
				emit(tl.event(status))
			}
			// A task that ended. The list normally follows, but a task can also just vanish.
			for i, task := range t.tasks {
				if task.ID == l.TaskID {
					t.tasks = append(t.tasks[:i], t.tasks[i+1:]...)
					emit(session.AdapterEvent{Kind: session.EventTasks, Tasks: append([]session.BackgroundTask(nil), t.tasks...)})
					break
				}
			}
		case l.Subtype == "compact_boundary":
			emit(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "compact:" + l.UUID, Type: "compaction", Status: session.ItemCompleted, Body: json.RawMessage(`{}`)}})
		case quietSystem[l.Subtype]:
		default:
			t.unknown("claude system/"+l.Subtype, raw)
		}

	case "stream_event":
		working()
		var ev struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type string `json:"type"`
			} `json:"content_block"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		}
		_ = json.Unmarshal(l.Event, &ev)
		id := pick(l.APIMessageID, ev.Message.ID)
		if id == "" {
			break
		}
		m := t.message(id)
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "text" || ev.ContentBlock.Type == "thinking" {
				m.blocks = append(m.blocks, &block{index: ev.Index, kind: ev.ContentBlock.Type})
			}
		case "content_block_delta":
			b := m.at(ev.Index)
			if b == nil {
				break
			}
			b.text.WriteString(ev.Delta.Text + ev.Delta.Thinking)
			if ev.Delta.Text != "" || ev.Delta.Thinking != "" {
				emit(textItem(id, b, parent, true))
			}
		}

	case "assistant":
		working()
		var m struct {
			ID      string `json:"id"`
			Content []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				ID       string          `json:"id"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
			} `json:"content"`
		}
		_ = json.Unmarshal(l.Message, &m)
		msg := t.message(pick(m.ID, l.UUID))
		for _, c := range m.Content {
			switch c.Type {
			case "text", "thinking":
				text := c.Text + c.Thinking
				b := msg.next(c.Type)
				if text != "" {
					b.text.Reset()
					b.text.WriteString(text)
				}
				b.final = true
				// Nothing streamed and nothing here: an empty thinking block, not worth a row.
				if b.text.Len() > 0 {
					emit(textItem(pick(m.ID, l.UUID), b, parent, false))
				}
			case "tool_use":
				emit(t.toolUse(c.ID, c.Name, c.Input, parent))
			case "redacted_thinking", "server_tool_use", "web_search_tool_result", "image", "document":
			default:
				t.unknown("claude content/"+c.Type, raw)
			}
		}

	case "user":
		if l.IsReplay {
			break // our own prompt, echoed
		}
		var m struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(l.Message, &m)
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			break // a string: a sub-agent's prompt, or a replayed prompt
		}
		for _, b := range blocks {
			if b.Type == "tool_result" {
				if e, ok := t.toolResult(b.ToolUseID, b.Content, b.IsError, l.ToolUseResult); ok {
					emit(e)
				}
			}
		}

	case "control_request":
		var req struct {
			Subtype     string          `json:"subtype"`
			ToolName    string          `json:"tool_name"`
			Input       json.RawMessage `json:"input"`
			Title       string          `json:"title"`
			BlockedPath string          `json:"blocked_path"`
			Suggestions json.RawMessage `json:"permission_suggestions"`
		}
		_ = json.Unmarshal(l.Request, &req)
		if req.Subtype != "can_use_tool" {
			// Hooks and anything else this client did not register for.
			res.Replies = append(res.Replies, controlReply(l.RequestID, "", "unsupported control request: "+req.Subtype))
			break
		}
		working()
		emit(t.permission(l.RequestID, req.ToolName, req.Input, req.Title, req.BlockedPath, req.Suggestions))

	case "control_cancel_request":
		if _, ok := t.requests[l.RequestID]; ok {
			delete(t.requests, l.RequestID)
			emit(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: l.RequestID, Outcome: session.RequestCancelled})
		}

	case "control_response":
		var r struct {
			Subtype   string          `json:"subtype"`
			RequestID string          `json:"request_id"`
			Error     string          `json:"error"`
			Response  json.RawMessage `json:"response"`
		}
		_ = json.Unmarshal(l.Response, &r)
		res.Control = &ControlResponse{RequestID: r.RequestID, OK: r.Subtype == "success", Error: r.Error, Body: r.Response}

	case "result":
		e := session.AdapterEvent{Kind: session.EventTurnEnded, Status: session.TurnCompleted}
		if l.Usage != nil {
			e.Usage = &session.Usage{Input: l.Usage.Input, Output: l.Usage.Output, CacheRead: l.Usage.CacheRead, CacheWrite: l.Usage.CacheWrite}
		}
		if l.IsError || strings.HasPrefix(l.Subtype, "error") {
			var text string
			_ = json.Unmarshal(l.ResultText, &text)
			switch {
			case t.interrupting:
				e.Status = session.TurnInterrupted
			default:
				e.Status = session.TurnFailed
				e.Failure = &session.Failure{Class: failureClass(l.APIErrorStatus, text), Message: pick(text, "The turn ended with "+pick(l.Subtype, "an error")+".")}
			}
		}
		t.inTurn, t.interrupting = false, false
		t.messages = map[string]*message{}
		for id := range t.requests {
			delete(t.requests, id)
		}
		emit(e)

	default:
		if l.Type == "rate_limit_event" && t.OnRateLimit != nil {
			t.OnRateLimit(raw)
		}
		if !quietTypes[l.Type] {
			t.unknown("claude "+l.Type, raw)
		}
	}
	return res
}

// unknown reports a shape this code has no mapping for. It is recorded for the flywheel and
// also put in the conversation, so nothing the CLI said disappears: one card per kind of
// shape, counting how often it has come.
func (t *Translator) unknown(where string, raw json.RawMessage) {
	if t.OnUnknown != nil {
		t.OnUnknown(where, raw)
	}
	if t.unknowns == nil {
		t.unknowns = map[string]int{}
	}
	t.unknowns[where]++
	sample := raw
	if len(sample) > 4096 {
		sample = append(append(json.RawMessage{}, raw[:4096]...), []byte("…")...)
	}
	body, _ := json.Marshal(map[string]any{"where": where, "sample": string(sample), "count": t.unknowns[where]})
	t.strays = append(t.strays, session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "unknown:" + where, Type: "unknown", Status: session.ItemCompleted, Body: body}})
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func failureClass(status *int, text string) string {
	lower := strings.ToLower(text)
	switch {
	case status != nil && *status == 429, strings.Contains(lower, "usage limit"), strings.Contains(lower, "rate limit"), strings.Contains(lower, "limit reached"):
		return "usage_limit"
	case status != nil && (*status == 401 || *status == 403):
		return "permission"
	default:
		return "provider"
	}
}

func (t *Translator) message(id string) *message {
	m := t.messages[id]
	if m == nil {
		m = &message{}
		t.messages[id] = m
	}
	return m
}

func (m *message) at(index int) *block {
	for _, b := range m.blocks {
		if b.index == index {
			return b
		}
	}
	return nil
}

// next is the block a completed text or thinking block belongs to: the first one of its kind
// that streamed and is not yet final, or a new one when nothing streamed.
func (m *message) next(kind string) *block {
	for _, b := range m.blocks {
		if b.kind == kind && !b.final {
			return b
		}
	}
	b := &block{index: 1000 + len(m.blocks), kind: kind}
	m.blocks = append(m.blocks, b)
	return b
}

func textItem(messageID string, b *block, parent string, streaming bool) session.AdapterEvent {
	typ, status := "assistant_message", session.ItemCompleted
	if b.kind == "thinking" {
		typ = "reasoning"
	}
	if streaming {
		status = session.ItemRunning
	}
	body, _ := json.Marshal(map[string]any{"text": b.text.String(), "streaming": streaming})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{
		Key: fmt.Sprintf("msg:%s:%d", messageID, b.index), ParentKey: parent, Type: typ, Status: status, Body: body}}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// toolUse turns a tool call into the item for what it does.
func (t *Translator) toolUse(id, name string, input json.RawMessage, parent string) session.AdapterEvent {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	tl := &tool{id: id, name: name, parent: parent}
	switch name {
	case "Bash":
		tl.kind = "command"
		tl.body = map[string]any{"command": str(in["command"]), "description": str(in["description"]), "background": in["run_in_background"] == true,
			"output": "", "outputTruncated": false, "exitCode": nil}
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		tl.kind = "file_change"
		kind := "update"
		if name == "Write" {
			kind = "add"
		}
		tl.body = map[string]any{"changes": []map[string]any{{"path": pick(str(in["file_path"]), str(in["notebook_path"])), "kind": kind, "diff": ""}}}
	case "WebSearch":
		tl.kind = "web_search"
		tl.body = map[string]any{"query": str(in["query"]), "results": []any{}}
	case "Agent", "Task":
		tl.kind = "subagent"
		tl.body = map[string]any{"title": str(in["description"]), "agentType": str(in["subagent_type"]), "prompt": str(in["prompt"]), "result": "", "childSessionId": nil}
	case "TodoWrite":
		tl.kind = "plan"
		var todos []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		}
		if raw, ok := in["todos"]; ok {
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &todos)
		}
		steps := make([]map[string]string, 0, len(todos))
		for _, todo := range todos {
			steps = append(steps, map[string]string{"text": todo.Content, "status": todo.Status})
		}
		tl.body = map[string]any{"steps": steps}
	default:
		tl.kind = "tool"
		var server any
		if parts := strings.SplitN(name, "__", 3); len(parts) == 3 && parts[0] == "mcp" {
			server = parts[1]
		}
		tl.body = map[string]any{"name": name, "server": server, "input": in, "output": "", "isError": false}
	}
	t.tools[id] = tl
	return tl.event(session.ItemRunning)
}

func (tl *tool) event(status string) session.AdapterEvent {
	body, _ := json.Marshal(tl.body)
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "tool:" + tl.id, ParentKey: tl.parent, Type: tl.kind, Status: status, Body: body}}
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func tail(s string) (string, bool) {
	if len(s) <= maxOutput {
		return s, false
	}
	return s[len(s)-maxOutput:], true
}

// toolResult finishes a tool's item with what it returned.
func (t *Translator) toolResult(id string, content json.RawMessage, isError bool, structured json.RawMessage) (session.AdapterEvent, bool) {
	tl := t.tools[id]
	if tl == nil {
		return session.AdapterEvent{}, false
	}
	delete(t.tools, id)
	if tl.kind == "subagent" && t.taskOpen[id] {
		// The call came back and the sub-agent is still going: it was sent to the background.
		// What came back is only "it has started", so the card stays as working until the task
		// itself says otherwise.
		if t.detached == nil {
			t.detached = map[string]*tool{}
		}
		t.detached[id] = tl
		tl.body["background"] = true
		return tl.event(session.ItemRunning), true
	}
	text, cut := tail(contentText(content))
	var extra struct {
		Type            string `json:"type"`
		Interrupted     bool   `json:"interrupted"`
		StructuredPatch []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	_ = json.Unmarshal(structured, &extra)
	status := session.ItemCompleted
	if isError {
		status = session.ItemFailed
	}
	switch tl.kind {
	case "command":
		tl.body["output"], tl.body["outputTruncated"] = text, cut
		if extra.Interrupted {
			status = session.ItemInterrupted
		}
	case "file_change":
		changes := tl.body["changes"].([]map[string]any)
		if extra.Type == "update" {
			changes[0]["kind"] = "update"
		}
		var diff strings.Builder
		for _, h := range extra.StructuredPatch {
			fmt.Fprintf(&diff, "@@ -%d,%d +%d,%d @@\n%s\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines, strings.Join(h.Lines, "\n"))
		}
		changes[0]["diff"], _ = tail(diff.String())
		if isError {
			tl.body["error"] = text
		}
	case "subagent":
		tl.body["result"] = text
	case "tool":
		tl.body["output"], tl.body["isError"] = text, isError
	}
	return tl.event(status), true
}

// permission turns the CLI asking to use a tool into a request for the user.
func (t *Translator) permission(id, toolName string, input json.RawMessage, title, blockedPath string, suggestions json.RawMessage) session.AdapterEvent {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	pending := &request{tool: toolName, input: input, suggestions: suggestions}
	t.requests[id] = pending
	open := &session.RequestOpen{Key: id, Answer: session.AnswerLive}
	detail := map[string]any{"tool": toolName, "input": in}
	allow := []session.Option{{Decision: "accept", Label: "Allow"}}
	if hasSuggestions(suggestions) {
		allow = append(allow, session.Option{Decision: "accept_session", Label: "Allow for this session"})
	}
	deny := []session.Option{{Decision: "decline", Label: "Deny"}, {Decision: "cancel", Label: "Deny and stop"}}
	switch toolName {
	case "Bash":
		open.Kind, open.Title = "command", "Run a command"
		detail["command"] = str(in["command"])
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		open.Kind, open.Title = "file_change", "Change a file"
		detail["paths"] = []string{pick(str(in["file_path"]), str(in["notebook_path"]))}
	case "AskUserQuestion":
		open.Kind, open.Title = "question", "Claude has a question"
		var qs struct {
			Questions []struct {
				Question    string `json:"question"`
				Header      string `json:"header"`
				MultiSelect bool   `json:"multiSelect"`
				Options     []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(input, &qs)
		for i, q := range qs.Questions {
			sq := session.Question{ID: fmt.Sprintf("q%d", i), Text: q.Question, Header: q.Header, Multi: q.MultiSelect, FreeText: true}
			for _, o := range q.Options {
				sq.Options = append(sq.Options, session.QuestionOption{Label: o.Label, Description: o.Description})
			}
			open.Questions = append(open.Questions, sq)
		}
		pending.questions = open.Questions
		allow, deny = []session.Option{{Decision: "accept", Label: "Answer"}}, []session.Option{{Decision: "decline", Label: "Skip"}}
	case "ExitPlanMode":
		open.Kind, open.Title = "plan", "Approve the plan"
		detail["plan"] = str(in["plan"])
		allow, deny = []session.Option{{Decision: "accept", Label: "Approve"}}, []session.Option{{Decision: "decline", Label: "Keep planning"}}
	default:
		open.Kind, open.Title = "tool", "Use "+toolName
	}
	if title != "" {
		open.Title = title
	}
	if blockedPath != "" {
		detail["blockedPath"] = blockedPath
	}
	open.Options = append(allow, deny...)
	open.Detail, _ = json.Marshal(detail)
	return session.AdapterEvent{Kind: session.EventRequestOpened, Request: open}
}

func hasSuggestions(raw json.RawMessage) bool {
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil && len(list) > 0
}

// ---- what we write to the CLI ----

func controlReply(requestID string, response any, errText string) map[string]any {
	if errText != "" {
		return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": requestID, "error": errText}}
	}
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": requestID, "response": response}}
}

// Answer builds the reply to a permission request, or false when the request is not open.
// Nothing is ever allowed except by this.
func (t *Translator) Answer(requestID string, a session.Answer) (map[string]any, bool) {
	pending := t.requests[requestID]
	if pending == nil {
		return nil, false
	}
	delete(t.requests, requestID)
	var input map[string]any
	_ = json.Unmarshal(pending.input, &input)
	if input == nil {
		input = map[string]any{}
	}
	switch a.Decision {
	case "accept", "accept_session", "":
		if a.Decision == "" && len(a.Answers) == 0 {
			break // no decision and no answers is not an approval
		}
		if len(pending.questions) > 0 {
			// The CLI wants each answer keyed by the question's own text.
			answers := map[string]string{}
			for _, q := range pending.questions {
				if v := a.Answers[q.ID]; len(v) > 0 {
					answers[q.Text] = strings.Join(v, ", ")
				}
			}
			input["answers"] = answers
		}
		response := map[string]any{"behavior": "allow", "updatedInput": input}
		if a.Decision == "accept_session" && hasSuggestions(pending.suggestions) {
			response["updatedPermissions"] = pending.suggestions
		}
		return controlReply(requestID, response, ""), true
	}
	message := "The user did not allow this tool call."
	if a.Feedback != "" {
		message = "The user declined this tool call and said: " + a.Feedback
	}
	response := map[string]any{"behavior": "deny", "message": message}
	if a.Decision == "cancel" {
		response["interrupt"] = true
	}
	return controlReply(requestID, response, ""), true
}

// UserLine is a prompt as the CLI takes it. images are already base64 blocks.
func UserLine(sessionID, uuid, text string, images []map[string]any, priority string) map[string]any {
	var content any = text
	if len(images) > 0 {
		blocks := []map[string]any{}
		if text != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		content = append(blocks, images...)
	}
	l := map[string]any{"type": "user", "uuid": uuid, "session_id": sessionID, "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": content}}
	if priority != "" {
		l["priority"] = priority
	}
	return l
}

// ControlRequest is a control request as the CLI takes it.
func ControlRequest(requestID string, request map[string]any) map[string]any {
	return map[string]any{"type": "control_request", "request_id": requestID, "request": request}
}

// CLIMode is the CLI's name for a permission mode.
func CLIMode(mode string, plan bool) string {
	if plan {
		return "plan"
	}
	switch mode {
	case session.ModeAcceptEdits:
		return "acceptEdits"
	case session.ModeAuto:
		return "auto"
	case session.ModeFullAccess:
		return "bypassPermissions"
	default:
		return "default"
	}
}

// OpenTools lists the tool calls still waiting for a result, oldest first (for tests).
func (t *Translator) OpenTools() []string {
	ids := make([]string, 0, len(t.tools))
	for id := range t.tools {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
