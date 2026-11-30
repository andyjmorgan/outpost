// Package codex drives the Codex CLI for the session service. It speaks the app-server's own
// protocol (JSON-RPC, one message per line, on `codex app-server`'s stdio) and reports what
// happens as the session contract's adapter events. Nothing outside this package knows a Codex
// frame.
package codex

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Translator turns app-server frames for one thread into adapter events. It is not safe for
// concurrent use; the runtime holds a lock around it.
type Translator struct {
	// OnUnknown is told about a frame or item this code has no mapping for.
	OnUnknown func(where string, raw json.RawMessage)
	// OnRateLimits is given the account's limits whenever the app-server reports them.
	OnRateLimits func(raw json.RawMessage)

	threadID string
	turnID   string
	inTurn   bool
	text     map[string]*strings.Builder // streamed text per item (message, reasoning, command output)
	changes  map[string][]string         // the paths of a file change, by item id
	requests map[string]*pending
	agents   map[string]*agent // sub-agents, by the thread each one runs in
	usage    *session.Usage
	failure  *session.Failure
	strays   []session.AdapterEvent
	unknowns map[string]int
}

// agent is a sub-agent: a thread of its own on the same app-server, drawn as one card in the
// conversation that started it, with what it does nested inside.
type agent struct {
	key, title, model, prompt, result, status string
}

func (a *agent) event() session.AdapterEvent {
	body, _ := json.Marshal(map[string]any{"title": a.title, "agentType": a.model, "prompt": a.prompt, "result": a.result, "childSessionId": strings.TrimPrefix(a.key, "agent:")})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: a.key, Type: "subagent", Status: a.status, Body: body}}
}

// agentTitle reads a sub-agent's path ("/root/count_to_five") as a name.
func agentTitle(path string) string {
	name := strings.ReplaceAll(path[strings.LastIndex(path, "/")+1:], "_", " ")
	if name == "" {
		return "Sub-agent"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

type pending struct {
	id        json.RawMessage // the JSON-RPC id, echoed in the reply
	method    string
	questions []session.Question
	always    json.RawMessage // the "always allow" decision the app-server offered, if any
	grant     json.RawMessage // the permissions asked for, granted as asked on accept
}

func NewTranslator() *Translator {
	return &Translator{text: map[string]*strings.Builder{}, changes: map[string][]string{}, requests: map[string]*pending{}, agents: map[string]*agent{}}
}

// Response is the app-server's answer to one of our calls.
type Response struct {
	ID     string
	Result json.RawMessage
	Error  string
}

// Result is what one frame amounted to.
type Result struct {
	Events   []session.AdapterEvent
	Replies  []any     // to write back, in order
	Response *Response // an answer to a call the runtime made
}

// unknown reports a shape this code has no mapping for. It is recorded for the flywheel and
// also put in the conversation, so nothing the app-server said disappears: one card per kind
// of shape, counting how often it has come.
func (t *Translator) unknown(where string, raw []byte) {
	if t.OnUnknown != nil {
		t.OnUnknown(where, append(json.RawMessage(nil), raw...))
	}
	if strings.HasPrefix(where, "item ") {
		return // an unknown item is already drawn, as a tool call by its own name
	}
	if t.unknowns == nil {
		t.unknowns = map[string]int{}
	}
	t.unknowns[where]++
	sample := string(raw)
	if len(sample) > 4096 {
		sample = sample[:4096] + "…"
	}
	body, _ := json.Marshal(map[string]any{"where": where, "sample": sample, "count": t.unknowns[where]})
	t.strays = append(t.strays, session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "unknown:" + where, Type: "unknown", Status: session.ItemCompleted, Body: body}})
}

// ThreadID is the native id of the conversation.
func (t *Translator) ThreadID() string { return t.threadID }

// TurnID is the turn in progress, or "".
func (t *Translator) TurnID() string {
	if !t.inTurn {
		return ""
	}
	return t.turnID
}

func (t *Translator) SetThread(id string) { t.threadID = id }

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Notifications that say nothing a session shows.
var quiet = map[string]bool{
	"thread/started": true, "thread/status/changed": true, "thread/readState/changed": true, "thread/settings/updated": true,
	"thread/queue/changed": true, "thread/goal/updated": true, "thread/goal/cleared": true, "thread/prediction/updated": true,
	"thread/environment/connected": true, "thread/environment/disconnected": true, "thread/section/changed": true,
	"thread/attachment/updated": true, "thread/project/updated": true, "project/changed": true,
	"mcpServer/startupStatus/updated": true, "mcpServer/oauthLogin/completed": true, "mcpServer/event/stream/notification": true,
	"configWarning": true, "deprecationNotice": true, "warning": true, "guardianWarning": true,
	"remoteControl/status/changed": true, "account/updated": true, "account/gatewayOAuth/changed": true, "account/login/completed": true,
	"skills/changed": true, "app/list/updated": true, "fs/changed": true,
	"hook/started": true, "hook/completed": true, "turn/diff/updated": true, "turn/moderationMetadata": true,
	"item/fileChange/outputDelta": true, "item/fileChange/patchUpdated": true, "item/mcpToolCall/progress": true,
	"item/reasoning/summaryPartAdded": true, "item/plan/delta": true, "item/commandExecution/terminalInteraction": true,
	"item/autoApprovalReview/started": true, "item/autoApprovalReview/completed": true, "autoApprovalReview/strictReviewRequired": true,
	"rawResponseItem/completed": true, "rawResponse/completed": true, "model/verification": true, "model/safetyBuffering/updated": true,
	"modelProvider/authRecoveryStarted": true, "modelProvider/authRecoveryCompleted": true,
	"command/exec/outputDelta": true, "process/outputDelta": true, "process/exited": true,
}

// Frame handles one line from the app-server.
func (t *Translator) Frame(raw []byte) (res Result) {
	var f frame
	if err := json.Unmarshal(raw, &f); err != nil {
		t.unknown("not json", raw)
		return
	}
	emit := func(e session.AdapterEvent) { res.Events = append(res.Events, e) }
	defer func() {
		res.Events = append(res.Events, t.strays...)
		t.strays = nil
	}()
	hasID := len(f.ID) > 0 && string(f.ID) != "null"
	switch {
	case f.Method == "" && hasID:
		r := &Response{ID: strings.Trim(string(f.ID), `"`), Result: f.Result}
		if f.Error != nil {
			r.Error = pick(f.Error.Message, "the request was refused")
		}
		res.Response = r
	case hasID:
		if ev, ok := t.request(f); ok {
			emit(ev)
		} else {
			// Something this client cannot do for it. Saying so beats leaving it waiting.
			t.unknown("request "+f.Method, raw)
			res.Replies = append(res.Replies, map[string]any{"id": f.ID, "error": map[string]any{"code": -32601, "message": "not supported by this client"}})
		}
	default:
		for _, e := range t.notification(f, raw) {
			emit(e)
		}
	}
	return
}

func (t *Translator) notification(f frame, raw []byte) (out []session.AdapterEvent) {
	var p struct {
		ThreadID   string          `json:"threadId"`
		TurnID     string          `json:"turnId"`
		ItemID     string          `json:"itemId"`
		Delta      string          `json:"delta"`
		Item       json.RawMessage `json:"item"`
		ThreadName string          `json:"threadName"`
		ToModel    string          `json:"toModel"`
		RequestID  json.RawMessage `json:"requestId"`
		WillRetry  bool            `json:"willRetry"`
		Error      *turnError      `json:"error"`
		Turn       *struct {
			ID     string     `json:"id"`
			Status string     `json:"status"`
			Error  *turnError `json:"error"`
		} `json:"turn"`
		Plan []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
		TokenUsage *struct {
			Total, Last tokens
			Window      *int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
		RateLimits json.RawMessage `json:"rateLimits"`
	}
	_ = json.Unmarshal(f.Params, &p)
	if p.ThreadID != "" && t.threadID != "" && p.ThreadID != t.threadID {
		// Another thread on the same process: a sub-agent's. What it does is shown inside its
		// card; its turns are not this session's turns.
		ag := t.agents[p.ThreadID]
		if ag == nil {
			return nil
		}
		var ev session.AdapterEvent
		ok := false
		switch f.Method {
		case "turn/started":
			// The sub-agent is working: for the first time, or again after being spoken to.
			ag.status = session.ItemRunning
			return []session.AdapterEvent{ag.event()}
		case "turn/completed":
			ag.status = session.ItemCompleted
			if p.Turn != nil && p.Turn.Status == "interrupted" {
				ag.status = session.ItemInterrupted
			} else if p.Turn != nil && p.Turn.Status == "failed" {
				ag.status = session.ItemFailed
			}
			return []session.AdapterEvent{ag.event()}
		case "item/started", "item/completed":
			// What it is told (at the start, and whenever it is spoken to again) is part of its
			// conversation, so it is drawn there.
			var told struct {
				Type    string `json:"type"`
				ID      string `json:"id"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(p.Item, &told) == nil && told.Type == "userMessage" {
				if f.Method != "item/completed" {
					return nil
				}
				var text []string
				for _, c := range told.Content {
					if c.Type == "text" && c.Text != "" {
						text = append(text, c.Text)
					}
				}
				body, _ := json.Marshal(map[string]any{"text": strings.Join(text, "\n"), "images": []string{}, "intent": "agent"})
				return []session.AdapterEvent{{Kind: session.EventItem, Item: &session.ItemUpdate{Key: told.ID, ParentKey: ag.key, Type: "user_message", Status: session.ItemCompleted, Body: body}}}
			}
			if ev, ok = t.item(p.Item, f.Method == "item/completed"); ok && ev.Item.Type == "assistant_message" && f.Method == "item/completed" {
				var said struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal(p.Item, &said)
				ag.result = said.Text // the last thing it says is its answer
			}
		case "item/agentMessage/delta":
			ev, ok = t.streamed(p.ItemID, "assistant_message", p.Delta), true
		case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
			ev, ok = t.streamed(p.ItemID, "reasoning", p.Delta), true
		case "item/commandExecution/outputDelta":
			t.builder(p.ItemID).WriteString(p.Delta)
		}
		if !ok || ev.Item == nil || ev.Item.Type == "subagent" {
			return nil
		}
		ev.Item.ParentKey = ag.key
		return []session.AdapterEvent{ev}
	}
	switch f.Method {
	case "turn/started":
		if p.Turn != nil {
			t.turnID = p.Turn.ID
		}
		t.inTurn, t.failure, t.usage = true, nil, nil
		return []session.AdapterEvent{{Kind: session.EventTurnStarted, NativeTurnID: t.turnID}}
	case "turn/completed":
		if p.Turn == nil {
			return nil
		}
		status := map[string]string{"completed": session.TurnCompleted, "interrupted": session.TurnInterrupted, "failed": session.TurnFailed}[p.Turn.Status]
		if status == "" {
			status = session.TurnCompleted
		}
		failure := t.failure
		if p.Turn.Error != nil {
			failure = p.Turn.Error.failure()
		}
		if status != session.TurnFailed {
			failure = nil
		} else if failure == nil {
			failure = &session.Failure{Class: "unknown", Message: "Codex did not say why the turn failed."}
		}
		t.inTurn = false
		return []session.AdapterEvent{{Kind: session.EventTurnEnded, Status: status, Failure: failure, Usage: t.usage}}
	case "error":
		if p.Error != nil && !p.WillRetry {
			t.failure = p.Error.failure()
		}
	case "item/started", "item/completed":
		if ev, ok := t.item(p.Item, f.Method == "item/completed"); ok {
			return []session.AdapterEvent{ev}
		}
	case "item/agentMessage/delta":
		return []session.AdapterEvent{t.streamed(p.ItemID, "assistant_message", p.Delta)}
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		return []session.AdapterEvent{t.streamed(p.ItemID, "reasoning", p.Delta)}
	case "item/commandExecution/outputDelta":
		t.builder(p.ItemID).WriteString(p.Delta)
	case "turn/plan/updated":
		steps := make([]map[string]string, 0, len(p.Plan))
		done := true
		for _, s := range p.Plan {
			status := map[string]string{"inProgress": "in_progress", "completed": "completed"}[s.Status]
			if status == "" {
				status = "pending"
			}
			done = done && status == "completed"
			steps = append(steps, map[string]string{"text": s.Step, "status": status})
		}
		status := session.ItemRunning
		if done {
			status = session.ItemCompleted
		}
		body, _ := json.Marshal(map[string]any{"steps": steps})
		return []session.AdapterEvent{{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "plan:" + p.TurnID, Type: "plan", Status: status, Body: body}}}
	case "thread/tokenUsage/updated":
		if u := p.TokenUsage; u != nil {
			t.usage = &session.Usage{Input: u.Total.Input, Output: u.Total.Output, CacheRead: u.Total.Cached, CacheWrite: u.Total.CacheWrite, Reasoning: u.Total.Reasoning}
			if u.Window != nil && *u.Window > 0 {
				return []session.AdapterEvent{{Kind: session.EventMeta, ContextUsage: &session.ContextUsage{Used: u.Last.Total, Window: *u.Window}}}
			}
		}
	case "thread/name/updated":
		if p.ThreadName != "" {
			return []session.AdapterEvent{{Kind: session.EventMeta, Title: &p.ThreadName}}
		}
	case "model/rerouted":
		if p.ToModel != "" {
			return []session.AdapterEvent{{Kind: session.EventMeta, Model: &p.ToModel}}
		}
	case "thread/compacted":
		return []session.AdapterEvent{{Kind: session.EventItem, Item: &session.ItemUpdate{Key: fmt.Sprintf("compact:%s:%d", p.TurnID, len(t.text)), Type: "compaction", Status: session.ItemCompleted, Body: json.RawMessage(`{}`)}}}
	case "serverRequest/resolved":
		// Answered, by us or by another client on the same thread. If it is still open here,
		// someone else did.
		key := "req:" + strings.Trim(string(p.RequestID), `"`)
		if _, open := t.requests[key]; open {
			delete(t.requests, key)
			return []session.AdapterEvent{{Kind: session.EventRequestClosed, RequestKey: key, Outcome: "resolved"}}
		}
	case "account/rateLimits/updated":
		if t.OnRateLimits != nil && len(p.RateLimits) > 0 {
			t.OnRateLimits(p.RateLimits)
		}
	case "thread/closed", "thread/archived", "thread/deleted", "thread/unarchived", "thread/reverted":
		// The conversation changed under us from another client; nothing to draw.
	default:
		if !quiet[f.Method] && !strings.HasPrefix(f.Method, "thread/realtime/") && !strings.HasPrefix(f.Method, "windows") &&
			!strings.HasPrefix(f.Method, "fuzzyFileSearch/") && !strings.HasPrefix(f.Method, "externalAgentConfig/") && !strings.HasPrefix(f.Method, "thread/search/") {
			t.unknown("notification "+f.Method, raw)
		}
	}
	return nil
}

type tokens struct {
	Total      int64 `json:"totalTokens"`
	Input      int64 `json:"inputTokens"`
	Cached     int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
	Reasoning  int64 `json:"reasoningOutputTokens"`
}

type turnError struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
	Details string          `json:"additionalDetails"`
}

func (e *turnError) failure() *session.Failure {
	info := strings.Trim(string(e.Info), `"`)
	class := "provider"
	switch {
	case info == "usageLimitExceeded" || info == "sessionBudgetExceeded" || strings.HasSuffix(info, "SpendLimitExceeded") || info == "rateLimitExceeded":
		class = "usage_limit"
	case strings.Contains(info, "ConnectionFailed") || strings.Contains(info, "StreamDisconnected"):
		class = "transport"
	case info == "unauthorized" || info == "sandboxError" || info == "tooManyDenials":
		class = "permission"
	}
	msg := e.Message
	if e.Details != "" && !strings.Contains(msg, e.Details) {
		msg = strings.TrimSpace(msg + "\n" + e.Details)
	}
	return &session.Failure{Class: class, Message: msg}
}

func (t *Translator) builder(id string) *strings.Builder {
	b := t.text[id]
	if b == nil {
		b = &strings.Builder{}
		t.text[id] = b
	}
	return b
}

func (t *Translator) streamed(id, typ, delta string) session.AdapterEvent {
	b := t.builder(id)
	b.WriteString(delta)
	body, _ := json.Marshal(map[string]any{"text": b.String(), "streaming": true})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: id, Type: typ, Status: session.ItemRunning, Body: body}}
}

const outputKeep = 64 << 10

// tail keeps the end of a long output, cut on a line where it can be.
func tail(s string) (string, bool) {
	if len(s) <= outputKeep {
		return s, false
	}
	s = s[len(s)-outputKeep:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < 4096 {
		s = s[i+1:]
	}
	return strings.ToValidUTF8(s, ""), true
}

// shown is the command a person would recognise: what the shell wrapper was asked to run.
func shown(command string, actions []struct {
	Command string `json:"command"`
}) string {
	if len(actions) > 0 {
		parts := make([]string, 0, len(actions))
		for _, a := range actions {
			if a.Command != "" {
				parts = append(parts, a.Command)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " | ")
		}
	}
	return command
}

func itemStatus(native string, completed bool) string {
	switch native {
	case "inProgress":
		if completed {
			return session.ItemCompleted
		}
		return session.ItemRunning
	case "failed":
		return session.ItemFailed
	case "declined":
		return session.ItemDeclined
	case "completed":
		return session.ItemCompleted
	}
	if completed {
		return session.ItemCompleted
	}
	return session.ItemRunning
}

// item maps a thread item to the contract's item for what it does.
func (t *Translator) item(raw json.RawMessage, completed bool) (session.AdapterEvent, bool) {
	var it struct {
		Type    string   `json:"type"`
		ID      string   `json:"id"`
		Text    string   `json:"text"`
		Summary []string `json:"summary"`
		Content []string `json:"content"`
		Status  string   `json:"status"`
		// commandExecution
		Command string `json:"command"`
		Actions []struct {
			Command string `json:"command"`
		} `json:"commandActions"`
		Output   *string `json:"aggregatedOutput"`
		ExitCode *int    `json:"exitCode"`
		// fileChange
		Changes []struct {
			Path string `json:"path"`
			Kind struct {
				Type string `json:"type"`
			} `json:"kind"`
			Diff string `json:"diff"`
		} `json:"changes"`
		// tool calls
		Server    string          `json:"server"`
		Tool      string          `json:"tool"`
		Namespace *string         `json:"namespace"`
		Arguments json.RawMessage `json:"arguments"`
		Result    *struct {
			Content    []json.RawMessage `json:"content"`
			Structured json.RawMessage   `json:"structuredContent"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		ContentItems []json.RawMessage `json:"contentItems"`
		Success      *bool             `json:"success"`
		// webSearch, imageView, collab
		Query     string   `json:"query"`
		Path      string   `json:"path"`
		Prompt    *string  `json:"prompt"`
		Receivers []string `json:"receiverThreadIds"`
		Review    string   `json:"review"`
		// subAgentActivity
		Kind          string  `json:"kind"`
		AgentThreadID string  `json:"agentThreadId"`
		AgentPath     string  `json:"agentPath"`
		Model         *string `json:"model"`
	}
	if json.Unmarshal(raw, &it) != nil || it.ID == "" && it.Type == "" {
		return session.AdapterEvent{}, false
	}
	emit := func(typ, status string, body map[string]any) (session.AdapterEvent, bool) {
		b, _ := json.Marshal(body)
		if completed {
			delete(t.text, it.ID)
		}
		return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: it.ID, Type: typ, Status: status, Body: b}}, true
	}
	done := session.ItemRunning
	if completed {
		done = session.ItemCompleted
	}
	switch it.Type {
	case "userMessage", "hookPrompt", "functionCallOutput":
		// The service recorded the message when it was sent; the rest is plumbing.
		return session.AdapterEvent{}, false
	case "agentMessage", "plan":
		text := it.Text
		if !completed && text == "" {
			if b := t.text[it.ID]; b != nil {
				text = b.String()
			} else {
				return session.AdapterEvent{}, false // nothing to show until the first words arrive
			}
		}
		return emit("assistant_message", done, map[string]any{"text": text, "streaming": !completed})
	case "reasoning":
		text := strings.TrimSpace(strings.Join(it.Summary, "\n\n"))
		if text == "" {
			text = strings.TrimSpace(strings.Join(it.Content, "\n\n"))
		}
		if text == "" {
			if b := t.text[it.ID]; b != nil {
				text = b.String()
			}
		}
		if text == "" {
			delete(t.text, it.ID)
			return session.AdapterEvent{}, false // reasoning with nothing to read
		}
		return emit("reasoning", done, map[string]any{"text": text, "streaming": !completed})
	case "commandExecution":
		out := ""
		if it.Output != nil {
			out = *it.Output
		} else if b := t.text[it.ID]; b != nil {
			out = b.String()
		}
		out, cut := tail(out)
		status := itemStatus(it.Status, completed)
		if completed && it.ExitCode != nil && *it.ExitCode != 0 {
			status = session.ItemFailed
		}
		return emit("command", status, map[string]any{"command": shown(it.Command, it.Actions), "description": "", "background": false,
			"output": out, "outputTruncated": cut, "exitCode": it.ExitCode})
	case "fileChange":
		changes := make([]map[string]any, 0, len(it.Changes))
		var paths []string
		for _, c := range it.Changes {
			kind := c.Kind.Type
			if kind != "add" && kind != "delete" {
				kind = "update"
			}
			diff, _ := tail(c.Diff)
			changes = append(changes, map[string]any{"path": c.Path, "kind": kind, "diff": diff})
			paths = append(paths, c.Path)
		}
		t.changes[it.ID] = paths
		if completed {
			defer delete(t.changes, it.ID)
		}
		return emit("file_change", itemStatus(it.Status, completed), map[string]any{"changes": changes})
	case "mcpToolCall", "dynamicToolCall":
		name, server := it.Tool, any(nil)
		if it.Type == "mcpToolCall" {
			name, server = "mcp__"+it.Server+"__"+it.Tool, it.Server
		} else if it.Namespace != nil && *it.Namespace != "" {
			name = *it.Namespace + "." + it.Tool
		}
		var input any
		_ = json.Unmarshal(it.Arguments, &input)
		if input == nil {
			input = map[string]any{}
		}
		output, isError := "", it.Error != nil || (it.Success != nil && !*it.Success)
		switch {
		case it.Error != nil:
			output = it.Error.Message
		case it.Result != nil:
			output = contentText(it.Result.Content)
			if output == "" && len(it.Result.Structured) > 0 && string(it.Result.Structured) != "null" {
				output = string(it.Result.Structured)
			}
		default:
			output = contentText(it.ContentItems)
		}
		output, _ = tail(output)
		status := itemStatus(it.Status, completed)
		if completed && isError {
			status = session.ItemFailed
		}
		return emit("tool", status, map[string]any{"name": name, "server": server, "input": input, "output": output, "isError": isError})
	case "webSearch":
		return emit("web_search", done, map[string]any{"query": it.Query, "results": []any{}})
	case "subAgentActivity":
		// A sub-agent starting, being spoken to, or finishing. One card per sub-agent, kept up
		// to date; the steps in between are its own thread's items.
		ag := t.agents[it.AgentThreadID]
		if ag == nil {
			if it.AgentThreadID == "" || it.Kind != "started" {
				return session.AdapterEvent{}, false
			}
			ag = &agent{key: "agent:" + it.AgentThreadID, title: agentTitle(it.AgentPath), status: session.ItemRunning}
			if it.Model != nil {
				ag.model = *it.Model
			}
			t.agents[it.AgentThreadID] = ag
		}
		switch it.Kind {
		case "completed":
			ag.status = session.ItemCompleted
		case "interrupted":
			ag.status = session.ItemInterrupted
		case "interacted":
			ag.status = session.ItemRunning
		}
		return ag.event(), true
	case "collabAgentToolCall":
		// Starting a sub-agent carries the prompt it was given. Waiting for one, listing them
		// and the rest are plumbing: the card already says what the sub-agent is doing.
		if it.Tool != "spawnAgent" || len(it.Receivers) == 0 {
			return session.AdapterEvent{}, false
		}
		ag := t.agents[it.Receivers[0]]
		if ag == nil {
			ag = &agent{key: "agent:" + it.Receivers[0], title: "Sub-agent", status: session.ItemRunning}
			if it.Model != nil {
				ag.model = *it.Model
			}
			t.agents[it.Receivers[0]] = ag
		}
		if it.Prompt != nil {
			ag.prompt = *it.Prompt
		}
		if it.Status == "failed" {
			ag.status = session.ItemFailed
		}
		return ag.event(), true
	case "contextCompaction":
		return emit("compaction", session.ItemCompleted, map[string]any{})
	case "imageView":
		return emit("tool", done, map[string]any{"name": "View image", "server": nil, "input": map[string]any{"path": it.Path}, "output": "", "isError": false})
	case "enteredReviewMode", "exitedReviewMode":
		text := "Review started."
		if it.Type == "exitedReviewMode" {
			text = "Review finished."
		}
		return emit("notice", session.ItemCompleted, map[string]any{"text": text, "tone": "muted"})
	case "sleep":
		return session.AdapterEvent{}, false // waiting is not a step worth a row
	case "imageGeneration":
		name := "Generate an image"
		return emit("tool", done, map[string]any{"name": name, "server": nil, "input": map[string]any{}, "output": "", "isError": false})
	}
	// A kind of item this code has not met. It is shown as a tool call by its own name, and
	// reported, rather than dropped.
	t.unknown("item "+it.Type, raw)
	var whole map[string]any
	_ = json.Unmarshal(raw, &whole)
	return emit("tool", done, map[string]any{"name": it.Type, "server": nil, "input": whole, "output": "", "isError": false})
}

// contentText joins the text parts of MCP-style content.
func contentText(parts []json.RawMessage) string {
	var out []string
	for _, raw := range parts {
		var c struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &c) == nil && c.Text != "" {
			out = append(out, c.Text)
		} else if len(raw) > 0 {
			out = append(out, string(raw))
		}
	}
	return strings.Join(out, "\n")
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ---- requests: the app-server waiting on the user ----

// request turns a server request into a request for the user. False means this client has no
// way to satisfy it.
func (t *Translator) request(f frame) (session.AdapterEvent, bool) {
	key := "req:" + strings.Trim(string(f.ID), `"`)
	p := &pending{id: append(json.RawMessage(nil), f.ID...), method: f.Method}
	open := &session.RequestOpen{Key: key, Answer: session.AnswerLive}
	detail := map[string]any{}
	deny := []session.Option{{Decision: "decline", Label: "Deny"}, {Decision: "cancel", Label: "Deny and stop"}}
	switch f.Method {
	case "item/commandExecution/requestApproval":
		var a struct {
			Command string `json:"command"`
			Cwd     string `json:"cwd"`
			Reason  string `json:"reason"`
			Actions []struct {
				Command string `json:"command"`
			} `json:"commandActions"`
			Available []json.RawMessage `json:"availableDecisions"`
			Network   json.RawMessage   `json:"networkApprovalContext"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "command", "Run a command"
		detail["command"], detail["cwd"] = shown(a.Command, a.Actions), a.Cwd
		if a.Reason != "" {
			detail["message"] = a.Reason
		}
		if len(a.Network) > 0 && string(a.Network) != "null" {
			open.Title = "Allow network access"
		}
		open.Options = []session.Option{{Decision: "accept", Label: "Allow"}}
		if len(a.Available) == 0 {
			open.Options = append(open.Options, session.Option{Decision: "accept_session", Label: "Allow for this session"})
			open.Options = append(open.Options, deny...)
			break
		}
		// The app-server says which answers it will take for this command.
		has := map[string]bool{}
		for _, d := range a.Available {
			var name string
			if json.Unmarshal(d, &name) == nil {
				has[name] = true
			} else if strings.Contains(string(d), "acceptWithExecpolicyAmendment") {
				p.always = append(json.RawMessage(nil), d...)
			}
		}
		switch {
		case has["acceptForSession"]:
			open.Options = append(open.Options, session.Option{Decision: "accept_session", Label: "Allow for this session"})
		case p.always != nil:
			open.Options = append(open.Options, session.Option{Decision: "accept_session", Label: "Always allow this command"})
		}
		if has["decline"] {
			open.Options = append(open.Options, session.Option{Decision: "decline", Label: "Deny"})
		}
		if has["cancel"] || !has["decline"] {
			open.Options = append(open.Options, session.Option{Decision: "cancel", Label: "Deny and stop"})
		}
	case "item/fileChange/requestApproval":
		var a struct {
			ItemID    string `json:"itemId"`
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "file_change", "Change a file"
		paths := t.changes[a.ItemID]
		if len(paths) > 1 {
			open.Title = fmt.Sprintf("Change %d files", len(paths))
		}
		if paths == nil {
			paths = []string{}
		}
		detail["paths"] = paths
		if a.Reason != "" {
			detail["message"] = a.Reason
		}
		if a.GrantRoot != "" {
			detail["blockedPath"] = a.GrantRoot
		}
		open.Options = append([]session.Option{{Decision: "accept", Label: "Allow"}, {Decision: "accept_session", Label: "Allow for this session"}}, deny...)
	case "item/tool/requestUserInput":
		var a struct {
			Questions []struct {
				ID       string `json:"id"`
				Header   string `json:"header"`
				Question string `json:"question"`
				IsOther  bool   `json:"isOther"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "question", "Codex has a question"
		for _, q := range a.Questions {
			sq := session.Question{ID: q.ID, Text: q.Question, Header: q.Header, FreeText: q.IsOther || len(q.Options) == 0}
			for _, o := range q.Options {
				sq.Options = append(sq.Options, session.QuestionOption{Label: o.Label, Description: o.Description})
			}
			open.Questions = append(open.Questions, sq)
		}
		p.questions = open.Questions
		open.Options = []session.Option{{Decision: "accept", Label: "Answer"}, {Decision: "decline", Label: "Skip"}}
	case "mcpServer/elicitation/request":
		var a struct {
			Server  string `json:"serverName"`
			Mode    string `json:"mode"`
			Message string `json:"message"`
			URL     string `json:"url"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "elicitation", pick(a.Server, "A tool server")+" needs something"
		detail["message"], detail["server"] = a.Message, a.Server
		if a.URL != "" {
			detail["url"] = a.URL
		}
		open.Options = []session.Option{{Decision: "accept", Label: "Done"}, {Decision: "decline", Label: "Cancel"}}
	case "item/permissions/requestApproval":
		var a struct {
			Reason      string          `json:"reason"`
			Cwd         string          `json:"cwd"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "tool", "Grant more access"
		var perms any
		_ = json.Unmarshal(a.Permissions, &perms)
		detail["tool"], detail["input"] = "permissions", perms
		if a.Reason != "" {
			detail["message"] = a.Reason
		}
		p.grant = a.Permissions
		open.Options = []session.Option{{Decision: "accept", Label: "Allow for this turn"}, {Decision: "accept_session", Label: "Allow for this session"}, {Decision: "decline", Label: "Deny"}}
	default:
		return session.AdapterEvent{}, false
	}
	open.Detail, _ = json.Marshal(detail)
	t.requests[key] = p
	return session.AdapterEvent{Kind: session.EventRequestOpened, Request: open}, true
}

// Answer builds the reply to a request from the user's decision. False means the request is
// not open (already answered, or never asked).
func (t *Translator) Answer(key string, a session.Answer) (any, bool) {
	p := t.requests[key]
	if p == nil {
		return nil, false
	}
	delete(t.requests, key)
	var result any
	switch p.method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		var decision any = map[string]string{"accept": "accept", "accept_session": "acceptForSession", "decline": "decline", "cancel": "cancel"}[a.Decision]
		if a.Decision == "accept_session" && p.always != nil {
			decision = p.always
		}
		if decision == "" || decision == nil {
			decision = "decline"
		}
		result = map[string]any{"decision": decision}
	case "item/tool/requestUserInput":
		answers := map[string]any{}
		if a.Decision != "decline" && a.Decision != "cancel" {
			for _, q := range p.questions {
				if v := a.Answers[q.ID]; len(v) > 0 {
					answers[q.ID] = map[string]any{"answers": v}
				}
			}
		}
		result = map[string]any{"answers": answers}
	case "mcpServer/elicitation/request":
		action := map[string]string{"accept": "accept", "accept_session": "accept", "cancel": "cancel"}[a.Decision]
		result = map[string]any{"action": pick(action, "decline"), "content": nil, "_meta": nil}
	case "item/permissions/requestApproval":
		granted, scope := json.RawMessage(`{}`), "turn"
		if a.Decision == "accept" || a.Decision == "accept_session" {
			granted = grant(p.grant)
			if a.Decision == "accept_session" {
				scope = "session"
			}
		}
		result = map[string]any{"permissions": granted, "scope": scope}
	}
	return map[string]any{"id": p.id, "result": result}, true
}

// grant is the permissions asked for, with the parts that were not asked for left out (the
// granted form has no nulls).
func grant(asked json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(asked, &m) != nil {
		return json.RawMessage(`{}`)
	}
	for k, v := range m {
		if string(v) == "null" {
			delete(m, k)
		}
	}
	out, _ := json.Marshal(m)
	return out
}

// InTurn reports whether a turn is in progress.
func (t *Translator) InTurn() bool { return t.inTurn }

// EndTurn ends the turn from this side, when the app-server will not (it exited mid-turn).
func (t *Translator) EndTurn(status string) session.AdapterEvent {
	t.inTurn = false
	return session.AdapterEvent{Kind: session.EventTurnEnded, Status: status, Usage: t.usage}
}
