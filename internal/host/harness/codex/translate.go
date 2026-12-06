// Package codex drives the Codex CLI for the session service. It speaks the app-server's own
// protocol (JSON-RPC, one message per line, on `codex app-server`'s stdio) and reports what
// happens as the session contract's adapter events. Nothing outside this package knows a Codex
// frame.
package codex

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpform"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpicon"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Translator turns app-server frames for one thread into adapter events. It is not safe for
// concurrent use; the runtime holds a lock around it.
type Translator struct {
	skillRevision uint64
	// OnUnknown is told about a frame or item this code has no mapping for.
	OnUnknown func(where string, raw json.RawMessage)
	// OnRateLimits is given the account's limits whenever the app-server reports them.
	OnRateLimits    func(raw json.RawMessage)
	onAccountChange func()
	// Icons are the MCP servers' icons, passed on with their tool steps once Icons.Fetch is set.
	Icons mcpicon.Servers
	// ImageDir is where a generated image Codex did not save itself is written, so clients can
	// read it as a file. Empty: such an image is not shown.
	ImageDir string

	threadID     string
	turnID       string
	reviewTurnID string // the enclosing turn named by enteredReviewMode
	inTurn       bool
	// A turn this client asked for: turn/start answers with its id before turn/started arrives,
	// and a stop or a steer in between needs that id.
	announced string
	lastEnded string
	starting  int // turn/start calls not yet answered
	// adrift: a sub-agent went on working after the turn that started it ended, and what it did
	// was reported with no turn of this thread's open. The session service holds that work in a
	// turn of its own, which ends when the sub-agent's turn does.
	adrift bool
	text   map[string]*strings.Builder // streamed text per item (message, reasoning, command output)
	// The whole of what a watched command printed, kept when its item completes (its card keeps
	// less), until the runtime takes it for the background terminal it ran in.
	watched  map[string]bool
	ended    map[string]endedOutput
	changes  map[string][]string // the paths of a file change, by item id
	requests map[string]*pending
	agents   map[string]*agent // sub-agents, by the thread each one runs in
	// The app-server reports the thread's running total of tokens. A turn's usage is the
	// difference from the total when it started; base is that starting total.
	total, base *tokens
	usage       *session.Usage
	failure     *session.Failure
	limits      json.RawMessage // the account's last reported limits, for when a quota runs out
	strays      []session.AdapterEvent
	unknowns    map[string]int
}

// agent is a sub-agent: a thread of its own on the same app-server, drawn as one card in the
// conversation that started it, with what it does nested inside.
type agent struct {
	key, title, model, prompt, result, status string
	// path is the agent's own address among its thread's agents ("/root/explore"): what a
	// message to it is sent to.
	path string
	// background: the turn that started it has ended while it still works. The session service
	// leaves such a card running when it settles that turn; the sub-agent's own turn ending is
	// what finishes it.
	direct                       *bool
	idleAt                       string
	background                   bool
	activeTurn, role             string
	idle                         bool
	turns, tools                 map[string]bool
	previousTurns, previousTools int
	unknownTotals                bool
}

func (a *agent) event() session.AdapterEvent {
	b := map[string]any{"title": a.title, "agentType": a.model, "prompt": a.prompt, "result": a.result, "childSessionId": strings.TrimPrefix(a.key, "agent:")}
	if !a.unknownTotals {
		b["turnCount"] = a.previousTurns + len(a.turns)
		b["toolCount"] = a.previousTools + len(a.tools)
	}
	if a.role != "" {
		b["role"] = a.role
	}
	if a.path != "" {
		b["agentPath"] = a.path
	}
	if a.direct != nil {
		b["canAcceptDirectInput"] = *a.direct
	}
	if a.idle && a.status == session.ItemRunning {
		b["activity"] = "idle"
		b["idleAt"] = a.idleAt
	}
	if a.model != "" {
		b["model"] = a.model
	}
	if a.background {
		b["background"] = true
	}
	body, _ := json.Marshal(b)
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
	// decisions maps each option offered to exactly what is sent for it. Nil means the
	// app-server did not list its decisions and the four plain ones are taken as named.
	decisions map[string]json.RawMessage
	grant     json.RawMessage // the permissions asked for, granted as asked on accept
	form      *mcpform.Form   // an MCP form, when its schema could be put as questions
	unmapped  bool            // an MCP form whose schema could not be: it can only be refused
}

func NewTranslator() *Translator {
	return &Translator{text: map[string]*strings.Builder{}, changes: map[string][]string{}, requests: map[string]*pending{}, agents: map[string]*agent{}}
}

// Response is the app-server's answer to one of our calls.
type Response struct {
	ID        string
	Result    json.RawMessage
	Error     string
	ErrorCode int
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
func (t *Translator) unknown(where string, raw []byte) { t.unknownUnder("", where, raw) }

// unknownUnder is unknown for a shape a sub-agent's thread sent: its card goes under that
// sub-agent's, and is counted apart from the same shape elsewhere.
func (t *Translator) unknownUnder(parent, where string, raw []byte) {
	if t.OnUnknown != nil {
		t.OnUnknown(where, append(json.RawMessage(nil), raw...))
	}
	if strings.HasPrefix(where, "item ") {
		return // an unknown item is already drawn, as a tool call by its own name
	}
	if t.unknowns == nil {
		t.unknowns = map[string]int{}
	}
	key := "unknown:" + where
	if parent != "" {
		key = "unknown:" + parent + ":" + where
	}
	t.unknowns[key]++
	sample := string(raw)
	if len(sample) > 4096 {
		sample = sample[:4096] + "…"
	}
	body, _ := json.Marshal(map[string]any{"where": where, "sample": sample, "count": t.unknowns[key]})
	t.strays = append(t.strays, session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, ParentKey: parent, Type: "unknown", Status: session.ItemCompleted, Body: body}})
}

// ThreadID is the native id of the conversation.
func (t *Translator) ThreadID() string { return t.threadID }

// TurnID is the turn in progress, or "". A turn this client started counts from the moment
// turn/start answered with its id, before turn/started arrives.
func (t *Translator) TurnID() string {
	if t.inTurn {
		return t.turnID
	}
	return t.announced
}

// LastEnded is the id of the turn that ended last.
func (t *Translator) LastEnded() string { return t.lastEnded }

// BeginStart notes that a turn/start is on its way; Started takes its answer.
func (t *Translator) BeginStart() { t.starting++ }

// Started takes the id turn/start answered with ("" when it failed).
func (t *Translator) Started(id string) {
	if t.starting > 0 {
		t.starting--
	}
	if id == "" || id == t.lastEnded || (t.inTurn && t.turnID == id) {
		return // already over, or already known from turn/started
	}
	t.announced = id
}

// Starting reports whether a turn/start has not been answered yet.
func (t *Translator) Starting() bool { return t.starting > 0 }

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
	"app/list/updated": true, "fs/changed": true,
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
	// Whatever was not understood goes out with this frame's events, so it is never held back
	// waiting for a frame that may not come (the last line before the process ends).
	defer func() {
		res.Events = append(res.Events, t.strays...)
		t.strays = nil
	}()
	var f frame
	if err := json.Unmarshal(raw, &f); err != nil {
		t.unknown("not json", raw)
		return
	}
	emit := func(e session.AdapterEvent) { res.Events = append(res.Events, e) }
	hasID := len(f.ID) > 0 && string(f.ID) != "null"
	switch {
	case f.Method == "skills/changed" && !hasID:
		t.skillRevision++
	case f.Method == "" && hasID:
		r := &Response{ID: strings.Trim(string(f.ID), `"`), Result: f.Result}
		if f.Error != nil {
			r.Error = cmp.Or(f.Error.Message, "the request was refused")
			r.ErrorCode = f.Error.Code
		}
		res.Response = r
	case hasID:
		if ev, ok := t.request(f); ok {
			emit(ev)
		} else {
			// Something this client cannot do for it. Saying so beats leaving it waiting.
			t.unknownUnder(t.requestParent(f), "request "+f.Method, raw)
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
		ThreadID string          `json:"threadId"`
		TurnID   string          `json:"turnId"`
		ItemID   string          `json:"itemId"`
		Delta    string          `json:"delta"`
		Item     json.RawMessage `json:"item"`
		Status   struct {
			Type string `json:"type"`
		} `json:"status"`
		Thread struct {
			ID     string `json:"id"`
			Parent string `json:"parentThreadId"`
			Role   string `json:"agentRole"`
			Direct *bool  `json:"canAcceptDirectInput"`
		} `json:"thread"`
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
	if f.Method == "account/updated" && t.onAccountChange != nil {
		var update struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(f.Params, &update)
		if update.Reason != "workspaceRoutingReady" {
			t.onAccountChange()
		}
	}
	if f.Method == "serverRequest/resolved" {
		// Answered, by us or by another client on the same thread. If it is still open here,
		// someone else did.
		key := "req:" + strings.Trim(string(p.RequestID), `"`)
		if _, open := t.requests[key]; open {
			delete(t.requests, key)
			return []session.AdapterEvent{{Kind: session.EventRequestClosed, RequestKey: key, Outcome: "resolved"}}
		}
		return nil
	}

	if f.Method == "thread/started" && p.Thread.Parent == t.threadID && p.Thread.ID != "" && t.threadID != "" {
		ag := t.agents[p.Thread.ID]
		if ag == nil {
			ag = &agent{key: "agent:" + p.Thread.ID, title: "Sub-agent", status: session.ItemRunning}
			t.agents[p.Thread.ID] = ag
		}
		ag.role, ag.direct = p.Thread.Role, p.Thread.Direct
		return []session.AdapterEvent{ag.event()}
	}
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
		case "thread/status/changed":
			if ag.status == session.ItemRunning && ag.activeTurn == "" {
				if !ag.idle && p.Status.Type == "idle" {
					ag.idleAt = time.Now().UTC().Format(time.RFC3339Nano)
				}
				ag.idle = p.Status.Type == "idle"
				return []session.AdapterEvent{ag.event()}
			}
			return nil
		case "turn/started":
			if p.Turn != nil && p.Turn.ID != "" {
				if ag.turns == nil {
					ag.turns = map[string]bool{}
				}
				if ag.turns[p.Turn.ID] {
					return nil
				}
				ag.turns[p.Turn.ID] = true
				ag.activeTurn = p.Turn.ID
			}
			ag.idle = false
			// The sub-agent is working: for the first time, or again after being spoken to.
			ag.status = session.ItemRunning
			return []session.AdapterEvent{ag.event()}
		case "turn/completed":
			if p.Turn != nil && p.Turn.ID != "" {
				if ag.turns == nil {
					ag.turns = map[string]bool{}
				}
				ag.turns[p.Turn.ID] = true
				if ag.activeTurn != "" && ag.activeTurn != p.Turn.ID {
					return []session.AdapterEvent{ag.event()}
				}
			}
			ag.activeTurn, ag.idle = "", false
			ag.status, ag.background = session.ItemCompleted, false
			if p.Turn != nil && p.Turn.Status == "interrupted" {
				ag.status = session.ItemInterrupted
			} else if p.Turn != nil && p.Turn.Status == "failed" {
				ag.status = session.ItemFailed
			}
			out := []session.AdapterEvent{ag.event()}
			if t.adrift && !t.inTurn && t.starting == 0 && !t.agentsWorking() {
				// The last of the work reported after this thread's turn ended is done, so the
				// turn the service holds it in ends too. Never while a turn of this thread is
				// running or being started: a sub-agent's turn does not end its parent's.
				t.adrift = false
				out = append(out, session.AdapterEvent{Kind: session.EventTurnEnded, Status: session.TurnCompleted})
			}
			return out
		case "item/started", "item/completed":
			// What it is told (at the start, and whenever it is spoken to again) is part of its
			// conversation, so it is drawn there.
			var told struct {
				Type    string `json:"type"`
				ID      string `json:"id"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					Path string `json:"path"`
				} `json:"content"`
			}
			if json.Unmarshal(p.Item, &told) == nil && told.Type == "userMessage" {
				if f.Method != "item/completed" {
					return nil
				}
				defer func() { out = t.adriftIf(out) }()
				var text []string
				images := []string{}
				for _, c := range told.Content {
					if c.Type == "localImage" && c.Path != "" {
						images = append(images, c.Path)
					}
					if c.Type == "text" && c.Text != "" {
						text = append(text, c.Text)
					}
				}
				body, _ := json.Marshal(map[string]any{"text": strings.Join(text, "\n"), "images": images, "intent": "agent"})
				return []session.AdapterEvent{{Kind: session.EventItem, Item: &session.ItemUpdate{Key: told.ID, ParentKey: ag.key, Type: "user_message", Status: session.ItemCompleted, Body: body}}}
			}
			ev, ok = t.item(ag.key, p.TurnID, p.Item, f.Method == "item/completed")
			if ok && ev.Request != nil {
				ev.Request.ParentKey = ag.key
				return []session.AdapterEvent{ev}
			}
			if ok && ev.Item.Type == "assistant_message" && f.Method == "item/completed" {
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
		case "thread/tokenUsage/updated", "error", "turn/plan/updated", "thread/name/updated", "model/rerouted", "thread/compacted":
			// The sub-agent's own totals, retries, plan and name: its card does not show them.
		default:
			t.unmapped(ag.key, f.Method, raw)
		}
		if !ok || ev.Item == nil || ev.Item.Type == "subagent" {
			return t.adriftIf(nil)
		}
		ev.Item.ParentKey = ag.key
		if f.Method == "item/started" || f.Method == "item/completed" {
			switch ev.Item.Type {
			case "command", "file_change", "tool", "web_search":
				if ag.tools == nil {
					ag.tools = map[string]bool{}
				}
				if !ag.tools[ev.Item.Key] {
					ag.tools[ev.Item.Key] = true
					out = append(out, ag.event())
				}
			}
		}
		return t.adriftIf(append(out, ev))
	}
	switch f.Method {
	case "turn/started":
		if p.Turn != nil {
			t.turnID = p.Turn.ID // interrupt targets the active worker, including during review
		}
		t.inTurn, t.failure, t.usage, t.announced, t.adrift = true, nil, nil, "", false
		t.base = t.total
		return []session.AdapterEvent{{Kind: session.EventTurnStarted, NativeTurnID: cmp.Or(t.reviewTurnID, t.turnID)}}
	case "turn/completed":
		if p.Turn == nil {
			return nil
		}
		t.lastEnded = p.Turn.ID
		t.reviewTurnID = ""
		if t.announced == p.Turn.ID {
			t.announced = ""
		}
		status := map[string]string{"completed": session.TurnCompleted, "interrupted": session.TurnInterrupted, "failed": session.TurnFailed}[p.Turn.Status]
		if status == "" {
			status = session.TurnCompleted
		}
		failure := t.failure
		if p.Turn.Error != nil {
			failure = p.Turn.Error.failure(t.limits)
		}
		if status != session.TurnFailed {
			failure = nil
		} else if failure == nil {
			failure = &session.Failure{Class: "unknown", Message: "Codex did not say why the turn failed."}
		}
		t.inTurn = false
		// A sub-agent still at work outlives this turn: its card says so, so that settling the
		// turn does not mark it finished.
		var out []session.AdapterEvent
		for _, ag := range t.agents {
			if ag.status == session.ItemRunning && !ag.background {
				ag.background = true
				out = append(out, ag.event())
			}
		}
		return append(out, session.AdapterEvent{Kind: session.EventTurnEnded, Status: status, Failure: failure, Usage: t.usage})
	case "error":
		if p.Error != nil && !p.WillRetry {
			t.failure = p.Error.failure(t.limits)
		}
	case "item/started", "item/completed":
		if ev, ok := t.item("", p.TurnID, p.Item, f.Method == "item/completed"); ok {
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
			if t.base == nil || u.Total.Total < t.base.Total {
				// The first report since this process opened the thread (a resumed or forked
				// thread's total already holds its earlier turns), or a total that went back:
				// what came before this one model call is the starting point.
				b := u.Total.minus(u.Last)
				t.base = &b
			}
			total := u.Total
			t.total = &total
			d := total.minus(*t.base)
			t.usage = &session.Usage{Input: d.Input, Output: d.Output, CacheRead: d.Cached, CacheWrite: d.CacheWrite, Reasoning: d.Reasoning}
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
	case "account/rateLimits/updated":
		if len(p.RateLimits) > 0 {
			t.limits = append(json.RawMessage(nil), p.RateLimits...)
			if t.OnRateLimits != nil {
				t.OnRateLimits(p.RateLimits)
			}
		}
	case "thread/closed", "thread/archived", "thread/deleted", "thread/unarchived", "thread/reverted":
		// The conversation changed under us from another client; nothing to draw.
	default:
		t.unmapped("", f.Method, raw)
	}
	return nil
}

// unmapped reports a notification this code has no mapping for, unless it is one known to say
// nothing a session shows.
// parent is the sub-agent's item key when the notification came from its thread.
func (t *Translator) unmapped(parent, method string, raw []byte) {
	if !quiet[method] && !strings.HasPrefix(method, "thread/realtime/") && !strings.HasPrefix(method, "windows") &&
		!strings.HasPrefix(method, "fuzzyFileSearch/") && !strings.HasPrefix(method, "externalAgentConfig/") && !strings.HasPrefix(method, "thread/search/") {
		t.unknownUnder(parent, "notification "+method, raw)
	}
}

func (t *Translator) agentsWorking() bool {
	for _, ag := range t.agents {
		if ag.status == session.ItemRunning {
			return true
		}
	}
	return false
}

// adriftIf notes that a sub-agent's work is being reported while this thread has no turn open
// or being started, so the service will hold it in a turn of its own (see adrift).
func (t *Translator) adriftIf(out []session.AdapterEvent) []session.AdapterEvent {
	if len(out) > 0 && !t.inTurn && t.starting == 0 && t.announced == "" {
		t.adrift = true
	}
	return out
}

type tokens struct {
	Total      int64 `json:"totalTokens"`
	Input      int64 `json:"inputTokens"`
	Cached     int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
	Reasoning  int64 `json:"reasoningOutputTokens"`
}

func (a tokens) minus(b tokens) tokens {
	sub := func(x, y int64) int64 { return max(x-y, 0) }
	return tokens{Total: sub(a.Total, b.Total), Input: sub(a.Input, b.Input), Cached: sub(a.Cached, b.Cached),
		CacheWrite: sub(a.CacheWrite, b.CacheWrite), Output: sub(a.Output, b.Output), Reasoning: sub(a.Reasoning, b.Reasoning)}
}

type turnError struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
	Details string          `json:"additionalDetails"`
}

func (e *turnError) failure(limits json.RawMessage) *session.Failure {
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
	f := &session.Failure{Class: class, Message: msg}
	if class == "usage_limit" {
		if at, ok := retryAt(msg, time.Now()); ok {
			f.ResetAt = &at
		} else if at, ok := exhaustedUntil(limits); ok {
			f.ResetAt = &at
		}
	}
	return f
}

var (
	retryAtRE = regexp.MustCompile(`(?i)try again at\s+(.+?)\.?\s*$`)
	retryInRE = regexp.MustCompile(`(?i)try again in\s+((?:\d+(?:\.\d+)?\s*[a-z]+[\s,]*(?:and\s+)?)+)`)
	partRE    = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*([a-z]+)`)
	ordinalRE = regexp.MustCompile(`(\d)(st|nd|rd|th)\b`)
)

// retryAt reads when a quota frees up from Codex's message for it: "… or try again at 3:04 PM."
// (today, or tomorrow if that has passed), "… try again at Dec 3rd, 2026 4:05 PM.", or "try
// again in 2 hours 5 minutes". Codex writes the time in this machine's own zone.
func retryAt(msg string, now time.Time) (time.Time, bool) {
	if m := retryAtRE.FindStringSubmatch(msg); m != nil {
		when := strings.TrimSpace(ordinalRE.ReplaceAllString(strings.Replace(m[1], " at ", " ", 1), "$1"))
		for _, layout := range []string{"Jan 2, 2006 3:04 PM", "Jan 2 2006 3:04 PM", "Jan 2, 3:04 PM", "Jan 2 3:04 PM"} {
			if at, err := time.ParseInLocation(layout, when, now.Location()); err == nil {
				if at.Year() == 0 {
					at = at.AddDate(now.Year(), 0, 0)
				}
				return at, true
			}
		}
		if at, err := time.ParseInLocation("3:04 PM", when, now.Location()); err == nil {
			at = time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
			if at.Before(now) {
				at = at.AddDate(0, 0, 1)
			}
			return at, true
		}
	}
	if m := retryInRE.FindStringSubmatch(msg); m != nil {
		var d time.Duration
		for _, part := range partRE.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.ParseFloat(part[1], 64)
			unit := map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "sec": time.Second, "second": time.Second, "seconds": time.Second,
				"m": time.Minute, "min": time.Minute, "mins": time.Minute, "minute": time.Minute, "minutes": time.Minute,
				"h": time.Hour, "hour": time.Hour, "hours": time.Hour, "d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour}[strings.ToLower(part[2])]
			d += time.Duration(n * float64(unit))
		}
		if d > 0 {
			return now.Add(d).Truncate(time.Second), true
		}
	}
	return time.Time{}, false
}

// exhaustedUntil is when the account's used-up limit window resets, from its last reported
// limits: the latest reset among the windows at 100%.
func exhaustedUntil(limits json.RawMessage) (time.Time, bool) {
	var l map[string]json.RawMessage
	if json.Unmarshal(limits, &l) != nil {
		return time.Time{}, false
	}
	var latest int64
	for _, raw := range l {
		var w struct {
			Used     *float64 `json:"usedPercent"`
			ResetsAt int64    `json:"resetsAt"`
		}
		if json.Unmarshal(raw, &w) == nil && w.Used != nil && *w.Used >= 100 && w.ResetsAt > latest {
			latest = w.ResetsAt
		}
	}
	if latest == 0 {
		return time.Time{}, false
	}
	return time.Unix(latest, 0).UTC(), true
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
type endedOutput struct {
	text  string
	whole bool // Codex's aggregated output, not only what streamed since the item last completed
}

// WatchOutput asks for the whole of what a command item printed to be kept when it completes:
// it runs in a background terminal, whose output is kept beyond its card.
func (t *Translator) WatchOutput(id string) {
	if t.watched == nil {
		t.watched = map[string]bool{}
	}
	t.watched[id] = true
}

// EndedOutput hands over, once, what a watched command printed by the time its item completed,
// and whether that is all of it (Codex's aggregate) or only what streamed.
func (t *Translator) EndedOutput(id string) (text string, whole, ok bool) {
	e, ok := t.ended[id]
	delete(t.ended, id)
	return e.text, e.whole, ok
}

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
// parent is the sub-agent's item key when the item came from its thread.
func (t *Translator) item(parent, turnID string, raw json.RawMessage, completed bool) (session.AdapterEvent, bool) {
	var it struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Text      string          `json:"text"`
		Questions json.RawMessage `json:"questions"`
		Summary   json.RawMessage `json:"summary"`
		Content   json.RawMessage `json:"content"`
		Status    string          `json:"status"`
		// commandExecution
		Command string `json:"command"`
		Actions []struct {
			Command string `json:"command"`
		} `json:"commandActions"`
		Cwd      string  `json:"cwd"`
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
		// An MCP result object on a tool call, image data (a string) on an image generation:
		// read per item type below, so neither shape sinks the other.
		Result json.RawMessage `json:"result"`
		Error  *struct {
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
		// imageGeneration
		RevisedPrompt *string         `json:"revisedPrompt"`
		SavedPath     *string         `json:"savedPath"`
		Failure       json.RawMessage `json:"failure"`
		// subAgentActivity
		Kind          string `json:"kind"`
		AgentThreadID string `json:"agentThreadId"`
		AgentPath     string `json:"agentPath"`
		Model         string `json:"model"`
	}
	if err := json.Unmarshal(raw, &it); err != nil {
		// A field of a shape this code does not expect. The item is still shown, as a tool
		// call by its own name, and reported.
		var head struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if json.Unmarshal(raw, &head) != nil || head.ID == "" {
			t.unknownUnder(parent, "undecodable item", raw)
			return session.AdapterEvent{}, false
		}
		t.unknown("item "+head.Type, raw)
		var whole any
		_ = json.Unmarshal(raw, &whole)
		b, _ := json.Marshal(map[string]any{"name": cmp.Or(head.Type, "item"), "server": nil, "input": clipped(whole), "output": "", "isError": false})
		status := session.ItemRunning
		if completed {
			status = session.ItemCompleted
		}
		return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: head.ID, Type: "tool", Status: status, Body: b}}, true
	}
	if it.ID == "" && it.Type == "" {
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
		if completed && it.Type == "agentMessage" && it.ID != "" {
			if request := messageQuestion(it.ID, it.Text, it.Questions); request != nil {
				delete(t.text, it.ID)
				return session.AdapterEvent{Kind: session.EventRequestOpened, Request: request}, true
			}
		}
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
		text := strings.TrimSpace(strings.Join(texts(it.Summary), "\n\n"))
		if text == "" {
			text = strings.TrimSpace(strings.Join(texts(it.Content), "\n\n"))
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
		if completed && t.watched[it.ID] {
			delete(t.watched, it.ID)
			if t.ended == nil {
				t.ended = map[string]endedOutput{}
			}
			t.ended[it.ID] = endedOutput{out, it.Output != nil}
		}
		out, cut := tail(out)
		status := itemStatus(it.Status, completed)
		if completed && it.ExitCode != nil && *it.ExitCode != 0 {
			status = session.ItemFailed
		}
		body := map[string]any{"command": shown(it.Command, it.Actions), "description": "", "background": false,
			"output": out, "outputTruncated": cut, "exitCode": it.ExitCode}
		if it.Cwd != "" {
			body["cwd"] = it.Cwd // where it ran, which can be other than the session's folder
		}
		return emit("command", status, body)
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
		var result *struct {
			Content    []json.RawMessage `json:"content"`
			Structured json.RawMessage   `json:"structuredContent"`
			Meta       json.RawMessage   `json:"_meta"`
		}
		if len(it.Result) > 0 && json.Unmarshal(it.Result, &result) != nil {
			result = nil
			t.unknown("item "+it.Type+" result", it.Result)
		}
		output, isError := "", it.Error != nil || (it.Success != nil && !*it.Success)
		switch {
		case it.Error != nil:
			output = it.Error.Message
		case result != nil:
			output = contentText(result.Content)
			if output == "" && len(result.Structured) > 0 && string(result.Structured) != "null" {
				output = string(result.Structured)
			}
		default:
			output = contentText(it.ContentItems)
		}
		output, _ = tail(output)
		status := itemStatus(it.Status, completed)
		if completed && isError {
			status = session.ItemFailed
		}
		body := map[string]any{"name": name, "server": server, "input": input, "output": output, "isError": isError}
		if it.Type == "mcpToolCall" {
			icon := t.Icons.Known(it.Server)
			if result != nil && result.Meta != nil {
				icon = t.Icons.Learn(it.Server, result.Meta)
			}
			mcpicon.Attach(body, icon)
		}
		return emit("tool", status, body)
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
			t.agents[it.AgentThreadID] = ag
		}
		if it.AgentPath != "" {
			ag.title, ag.path = agentTitle(it.AgentPath), it.AgentPath
		}
		ag.model = cmp.Or(it.Model, ag.model)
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
			t.agents[it.Receivers[0]] = ag
		}
		ag.model = cmp.Or(ag.model, it.Model)
		if it.Prompt != nil {
			ag.prompt = *it.Prompt
		}
		if it.Status == "failed" {
			ag.status = session.ItemFailed
		}
		return ag.event(), true
	case "contextCompaction":
		return emit("compaction", done, map[string]any{})
	case "imageView":
		return emit("tool", done, map[string]any{"name": "View image", "server": nil, "input": map[string]any{"path": it.Path}, "output": "", "isError": false})
	case "enteredReviewMode", "exitedReviewMode":
		if it.Type == "enteredReviewMode" && parent == "" {
			t.reviewTurnID = turnID
		}
		text := "Review started."
		if it.Type == "exitedReviewMode" {
			if it.Review != "" {
				return emit("assistant_message", done, map[string]any{"text": it.Review, "streaming": false})
			}
			text = "Review finished."
		}
		return emit("notice", session.ItemCompleted, map[string]any{"text": text, "tone": "muted"})
	case "sleep":
		return session.AdapterEvent{}, false // waiting is not a step worth a row
	case "imageGeneration":
		// The picture travels as a file on the machine, read like any other image a client
		// shows. Its data, often megabytes, is never put in the item.
		status := itemStatus(it.Status, completed)
		failure := imageFailure(it.Failure)
		if failure != "" || (completed && status == session.ItemFailed) {
			status = session.ItemFailed
			failure = cmp.Or(failure, "The image could not be generated.")
		}
		var path any
		if status == session.ItemCompleted {
			if p := t.imagePath(it.ID, it.SavedPath, it.Result); p != "" {
				path = p
			}
		}
		var revised any
		if it.RevisedPrompt != nil && *it.RevisedPrompt != "" {
			revised = *it.RevisedPrompt
		}
		var failed any
		if failure != "" {
			failed = failure
		}
		return emit("image_generation", status, map[string]any{"path": path, "revisedPrompt": revised, "failure": failed})
	}
	// A kind of item this code has not met. It is shown as a tool call by its own name, and
	// reported, rather than dropped.
	t.unknown("item "+it.Type, raw)
	var whole any
	_ = json.Unmarshal(raw, &whole)
	return emit("tool", done, map[string]any{"name": it.Type, "server": nil, "input": clipped(whole), "output": "", "isError": false})
}

// imagePath is where a generated image is on the machine: where Codex saved it, or else where
// its data is written now, under ImageDir. It is empty when there is no image to show.
func (t *Translator) imagePath(id string, saved *string, result json.RawMessage) string {
	// A path from the root counts on every system. On Windows filepath.IsAbs also wants a drive,
	// which Codex's own paths there have; a recording made on Unix must read the same anywhere.
	if saved != nil && (filepath.IsAbs(*saved) || strings.HasPrefix(*saved, "/")) {
		return *saved
	}
	var data string
	if t.ImageDir == "" || id == "" || json.Unmarshal(result, &data) != nil || data == "" {
		return ""
	}
	if i := strings.Index(data, ";base64,"); strings.HasPrefix(data, "data:") && i > 0 {
		data = data[i+len(";base64,"):]
	}
	img, err := base64.StdEncoding.DecodeString(strings.TrimSpace(data))
	if err != nil || len(img) == 0 {
		return ""
	}
	ext := ".png"
	switch kind := http.DetectContentType(img); kind {
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	}
	dir := filepath.Join(t.ImageDir, cmp.Or(unsafeName.ReplaceAllString(t.threadID, "_"), "outpost"))
	path := filepath.Join(dir, unsafeName.ReplaceAllString(id, "_")+ext)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(path, img, 0o600) != nil {
		return ""
	}
	return path
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]|^\.+`)

// imageFailure says why an image was not generated, from Codex's failure object.
func imageFailure(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var f struct {
		Type     string `json:"type"`
		ResetsAt *int64 `json:"resetsAt"`
		Message  string `json:"message"`
	}
	_ = json.Unmarshal(raw, &f)
	switch {
	case f.Type == "usageLimitExceeded" && f.ResetsAt != nil && *f.ResetsAt > 0:
		return "The image generation limit was reached. It resets at " + time.Unix(*f.ResetsAt, 0).UTC().Format("15:04 UTC on 2 January") + "."
	case f.Type == "usageLimitExceeded":
		return "The image generation limit was reached."
	case f.Message != "":
		return f.Message
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return text
	}
	return "The image could not be generated."
}

// clipped is a decoded item with each long string cut short, for showing an item this code
// cannot read: a payload in it (an image's data, say) is not dumped as text.
func clipped(v any) any {
	const most = 2000
	switch v := v.(type) {
	case string:
		if len(v) > most {
			return strings.ToValidUTF8(v[:most], "") + fmt.Sprintf("… (%d bytes)", len(v))
		}
	case map[string]any:
		for k, e := range v {
			v[k] = clipped(e)
		}
	case []any:
		for i, e := range v {
			v[i] = clipped(e)
		}
	}
	return v
}

// texts reads a list that holds strings, or parts with a text field.
func texts(raw json.RawMessage) []string {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, part := range list {
		var s string
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(part, &s) == nil {
			out = append(out, s)
		} else if json.Unmarshal(part, &p) == nil && p.Text != "" {
			out = append(out, p.Text)
		}
	}
	return out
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

// ---- requests: the app-server waiting on the user ----

// A question delivered as an agent message has no RPC id. Its answer is a new
// user message, even if Codex is still working on the turn that asked it.
func messageQuestion(id, text string, raw json.RawMessage) *session.RequestOpen {
	var fields []struct {
		Title   string   `json:"title"`
		Options []string `json:"options"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	if len(fields) == 0 {
		return nil
	}
	request := &session.RequestOpen{Key: id, Kind: "question", Title: "Codex has a question", Answer: session.AnswerMessage, Options: questionActions()}
	var rendered []string
	for i, field := range fields {
		if strings.TrimSpace(field.Title) == "" {
			return nil // show the original message if its questions cannot be presented
		}
		q := session.Question{ID: fmt.Sprintf("q%d", i), Text: field.Title, FreeText: true}
		lines := []string{field.Title}
		for _, label := range field.Options {
			if strings.TrimSpace(label) != "" {
				q.Options = append(q.Options, session.QuestionOption{Label: label})
				lines = append(lines, "- "+label)
			}
		}
		request.Questions = append(request.Questions, q)
		rendered = append(rendered, strings.Join(lines, "\n"))
	}
	// Codex also renders the questions into text for plain-text clients. Keep any
	// accompanying prose without showing the same questions twice.
	if context := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), strings.Join(rendered, "\n\n"))); context != "" {
		request.Detail, _ = json.Marshal(map[string]string{"message": context})
	}
	return request
}

func questionActions() []session.Option {
	return []session.Option{{Decision: "accept", Label: "Answer"}, {Decision: "decline", Label: "Skip"}}
}

// request turns a server request into a request for the user. False means this client has no
// way to satisfy it.
// requestParent is the sub-agent's item key when a request came from its thread, or "".
func (t *Translator) requestParent(f frame) string {
	var source struct{ ThreadID string }
	if json.Unmarshal(f.Params, &source) == nil {
		if ag := t.agents[source.ThreadID]; ag != nil {
			return ag.key
		}
	}
	return ""
}

func (t *Translator) request(f frame) (session.AdapterEvent, bool) {
	key := "req:" + strings.Trim(string(f.ID), `"`)
	p := &pending{id: append(json.RawMessage(nil), f.ID...), method: f.Method}
	open := &session.RequestOpen{Key: key, Answer: session.AnswerLive, ParentKey: t.requestParent(f)}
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
		if len(a.Available) == 0 {
			open.Options = append([]session.Option{{Decision: "accept", Label: "Allow"}, {Decision: "accept_session", Label: "Allow for this session"}}, deny...)
			break
		}
		// The app-server says which answers it will take for this command, and those are the
		// buttons: none is added, and each sends the decision its label names.
		listed := map[string]json.RawMessage{}
		for _, d := range a.Available {
			var name string
			if json.Unmarshal(d, &name) == nil {
				listed[name] = d
				continue
			}
			var amend map[string]json.RawMessage
			if json.Unmarshal(d, &amend) == nil {
				for k := range amend {
					listed[k] = d
				}
			}
		}
		p.decisions = map[string]json.RawMessage{}
		offer := func(decision, label string, raw json.RawMessage) {
			p.decisions[decision] = raw
			open.Options = append(open.Options, session.Option{Decision: decision, Label: label})
		}
		if d, ok := listed["accept"]; ok {
			offer("accept", "Allow", d)
		}
		// The contract has one "for longer" answer. Allowing for this session is what it means;
		// a rule kept beyond the session is offered under its own name only when that is all
		// there is.
		if d, ok := listed["acceptForSession"]; ok {
			offer("accept_session", "Allow for this session", d)
		} else if d, ok := listed["acceptWithExecpolicyAmendment"]; ok {
			offer("accept_session", "Always allow this command", d)
		}
		if d, ok := listed["decline"]; ok {
			offer("decline", "Deny", d)
		}
		if d, ok := listed["cancel"]; ok {
			offer("cancel", "Deny and stop", d)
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
		open.Options = questionActions()
	case "mcpServer/elicitation/request":
		var a struct {
			Server  string          `json:"serverName"`
			Mode    string          `json:"mode"`
			Message string          `json:"message"`
			URL     string          `json:"url"`
			Schema  json.RawMessage `json:"requestedSchema"`
		}
		_ = json.Unmarshal(f.Params, &a)
		open.Kind, open.Title = "elicitation", cmp.Or(a.Server, "A tool server")+" needs something"
		detail["message"], detail["server"] = a.Message, a.Server
		if a.URL != "" {
			detail["url"] = a.URL
		}
		if a.Mode == "url" || (a.Mode == "" && a.URL != "") {
			open.Options = []session.Option{{Decision: "accept", Label: "Done"}, {Decision: "decline", Label: "Cancel"}}
			break
		}
		// A form: its fields become questions, and the answers become what is sent back.
		if fm, ok := mcpform.Parse(a.Schema); ok {
			p.form, open.Questions, p.questions = fm, fm.Questions, fm.Questions
			open.Options = []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}
			break
		}
		// A form this client cannot draw. Accepting it would send the server nothing in place
		// of what it asked for, so it can only be refused.
		p.unmapped = true
		if len(a.Schema) > 0 {
			var schema any
			_ = json.Unmarshal(a.Schema, &schema)
			detail["schema"] = schema
		}
		open.Options = []session.Option{{Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}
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
		plain := map[string]string{"accept": "accept", "accept_session": "acceptForSession", "decline": "decline", "cancel": "cancel"}
		var decision any = plain[a.Decision]
		if p.decisions != nil {
			if d, ok := p.decisions[a.Decision]; ok {
				decision = d // exactly what the app-server listed for this button
			} else if a.Decision != "decline" && a.Decision != "cancel" {
				// Not offered: nothing is ever allowed that the app-server did not list. A
				// refusal is always taken (Codex accepts decline even when it lists only cancel).
				decision = "decline"
			}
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
		action := cmp.Or(map[string]string{"accept": "accept", "accept_session": "accept", "cancel": "cancel"}[a.Decision], "decline")
		var content any
		switch {
		case action == "accept" && p.unmapped:
			action = "decline" // never an accept with nothing in it
		case action == "accept" && p.form != nil:
			content = p.form.Content(a.Answers)
		}
		result = map[string]any{"action": action, "content": content, "_meta": nil}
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

// Gone settles what the process took with it when it ended: sub-agents still at work, whose
// cards the service would otherwise leave running (it does not settle background ones).
func (t *Translator) Gone() []session.AdapterEvent {
	var out []session.AdapterEvent
	for _, ag := range t.agents {
		if ag.status == session.ItemRunning {
			ag.status, ag.background = session.ItemInterrupted, false
			out = append(out, ag.event())
		}
	}
	return out
}

// EndTurn ends the turn from this side, when the app-server will not (it exited mid-turn).
func (t *Translator) EndTurn(status string) session.AdapterEvent {
	t.inTurn = false
	return session.AdapterEvent{Kind: session.EventTurnEnded, Status: status, Usage: t.usage}
}
