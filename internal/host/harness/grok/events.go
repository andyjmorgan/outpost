package grok

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Notifications that need nothing done. The first group is Grok keeping its own apps' chrome up
// to date. prompt_complete repeats what the answer to session/prompt says, which is what ends
// the turn here. A tool server's link and sign-in are not shown yet. monitor_event says a
// background command printed something Grok was watching for: Grok starts a turn to say so.
// _x.ai/session/update carries what a session did before, when one is loaded.
var quietMethods = map[string]bool{
	"_x.ai/sessions/changed": true, "_x.ai/settings/update": true,
	"_x.ai/announcements/update": true, "_x.ai/mcp_initialized": true, "_x.ai/mcp/init_progress": true,
	"_x.ai/mcp/tools_changed": true, "_x.ai/agent_host/session_ended": true,
	"_x.ai/session/prompt_complete": true,
	"_x.ai/mcp/elicit_complete":     true, "_x.ai/mcp/sign_in": true,
	"_x.ai/monitor_event": true, "_x.ai/session/update": true,
}

// The kinds of _x.ai/session_notification that need nothing done. response_completed repeats
// usage the prompt's answer carries; the title comes as a standard session_info_update as well
// as session_summary_generated; model_changed reports the choice before the one just made, so
// the answer to session/set_config_option is what is believed; interaction_resolved and
// plan_executing follow an answer this client gave; hook_annotation says why a hook refused a
// call, which the call's own item says too; background_tasks lists what a loaded session left.
// memory_dream_queued and memory_dream_started say Grok is about to fold what it noted into its
// memory: only how that came out is shown (dreamed).
var quietKinds = map[string]bool{
	"response_started": true, "response_completed": true,
	"session_summary_generated": true, "last_turn_summary": true, "model_changed": true,
	"interaction_resolved": true, "hook_run_started": true, "hook_execution": true, "hooks_changed": true,
	"hook_annotation": true, "plan_executing": true, "background_tasks": true, "monitor_event": true,
	"memory_dream_queued": true, "memory_dream_started": true,
}

func (f *flavour) Notification(s *acp.State, method string, params json.RawMessage) bool {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    json.RawMessage
		Meta      struct {
			Replay bool `json:"isReplay"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	var u struct {
		SessionUpdate string
		PromptID      string `json:"prompt_id"`
		StopReason    string `json:"stop_reason"`
		Usage         *tokens
		Error         *acp.RPCError
	}
	_ = json.Unmarshal(p.Update, &u)
	// A sub-agent is a session of its own on the same connection. What it says of its queue and
	// its turns is not this session's; what it leaves running in the background is.
	own := p.SessionID == "" || p.SessionID == s.SessionID()
	switch {
	case p.Meta.Replay:
		return true // what happened before this process, said again
	case method == "_x.ai/task_backgrounded" || method == "_x.ai/task_completed" || (method == "_x.ai/session_notification" && strings.HasPrefix(u.SessionUpdate, "task_")):
		// Sent under a method of their own, and also listed as a kind of notification.
		if !f.ours(s, p.SessionID) {
			return true
		}
		if u.SessionUpdate == "task_backgrounded" {
			f.backgrounded(s, p.SessionID, p.Update)
		} else if u.SessionUpdate == "task_completed" {
			f.completed(s, p.Update)
		}
		return true
	case !own:
		if method == "_x.ai/session_notification" && f.children[p.SessionID] != nil {
			f.agentNote(s, u.SessionUpdate, p.Update) // a sub-agent's own sub-agents
		}
		return true
	case quietMethods[method]:
		return true
	case method == "_x.ai/queue/changed":
		f.queued(s, params)
		return true
	case method == "_x.ai/session/interjection":
		f.interjected(params)
		return true
	case method == "_x.ai/agent_host/goal":
		f.goalState(s, params)
		return true
	case method == "_x.ai/models/update":
		f.modelsChanged(params)
		return true
	case method != "_x.ai/session_notification":
		return false
	}
	switch {
	case u.SessionUpdate == "turn_completed":
		// The answer to session/prompt says the same of a turn that has one. A turn Grok started
		// by itself has no other end.
		if id := ownTurn(u.PromptID); id != "" {
			f.remoteEnded(s, id, u.StopReason, u.Usage, u.Error)
		}
	case f.agentNote(s, u.SessionUpdate, p.Update):
	case u.SessionUpdate == "auto_compact_started" || u.SessionUpdate == "auto_compact_completed":
		f.compaction(s, u.SessionUpdate, p.Update)
	case u.SessionUpdate == "retry_state":
		f.retry(s, p.Update)
	case u.SessionUpdate == "memory_dream_completed":
		f.dreamed(s, p.Update)
	case u.SessionUpdate == "goal_updated":
		f.goalProgress(s, p.Update)
	case !quietKinds[u.SessionUpdate]:
		s.Unknown("notification "+method+" "+u.SessionUpdate, params)
	}
	return true
}

// modelsChanged takes the model list Grok pushes when it changes, in the shape of the answer to
// _x.ai/models/list: the context meter and the model picker use it at once, rather than when
// the session is next opened or the catalog next asks.
func (f *flavour) modelsChanged(params json.RawMessage) {
	var l models
	if json.Unmarshal(params, &l) != nil || len(l.AvailableModels) == 0 {
		return
	}
	f.mu.Lock()
	if f.windows == nil {
		f.windows = map[string]int64{} // pushed before the session was opened
	}
	for _, m := range l.AvailableModels {
		if m.Meta.TotalContextTokens > 0 {
			f.windows[m.ModelID] = m.Meta.TotalContextTokens
		}
	}
	f.mu.Unlock()
	if picker := l.picker(); len(picker) > 0 && f.a.OnModels != nil {
		f.a.OnModels(picker)
	}
}

// agentNote takes what Grok says of a sub-agent of the session a notification is for.
func (f *flavour) agentNote(s *acp.State, kind string, update json.RawMessage) bool {
	switch kind {
	case "subagent_spawned":
		f.spawnedNote(s, update)
	case "subagent_finished":
		f.finishedNote(s, update)
	default:
		return false
	}
	return true
}

// compaction shows Grok making its context smaller, by itself or for /compact, and how full the
// context is afterwards.
func (f *flavour) compaction(s *acp.State, kind string, raw json.RawMessage) {
	var p struct {
		Before int64 `json:"tokens_before"`
		After  int64 `json:"tokens_after"`
	}
	_ = json.Unmarshal(raw, &p)
	switch {
	case !s.Active():
		return // no turn to show it in
	case kind == "auto_compact_started":
		if f.compacting == "" {
			f.compacting = "compact:" + wire.NewUUID()
			f.compacted(s, session.ItemRunning, 0, 0)
		}
		return
	case f.compacting == "":
		f.compacting = "compact:" + wire.NewUUID()
	}
	f.compacted(s, session.ItemCompleted, p.Before, p.After)
	f.compacting = ""
	f.context(s, p.After)
}

func (f *flavour) compacted(s *acp.State, status string, before, after int64) {
	body := object{}
	if before > 0 && after > 0 {
		body["before"], body["after"] = before, after
	}
	s.FinishText()
	s.Item(f.compacting, "", "compaction", status, body)
}

// dreamed shows that Grok folded what it noted in earlier turns into its memory (Dream), which it
// does by itself between turns and for /dream. Grok says how that came out in one word, with no
// counts: "completed" when memory changed, "no work" when there was nothing to fold in. Only a
// change is worth a line, and one that did nothing or did not finish is not the person's to mend.
func (f *flavour) dreamed(s *acp.State, raw json.RawMessage) {
	var p struct{ Result string }
	_ = json.Unmarshal(raw, &p)
	if p.Result == "completed" {
		f.notice(s, "Memory updated", "")
	}
}

// retry shows Grok trying a model call again after an error: it does so for minutes before it
// gives up. One notice is kept up to date, and says how it came out once the turn goes on
// (proceeded) or ends.
func (f *flavour) retry(s *acp.State, raw json.RawMessage) {
	var p struct {
		Type    string
		Attempt int
		Max     int `json:"max_retries"`
		Message string
	}
	_ = json.Unmarshal(raw, &p)
	switch {
	case !s.Active():
	case p.Type == "retrying":
		if f.retrying == "" {
			f.retrying = "notice:" + wire.NewUUID()
		}
		f.attempts = max(p.Attempt, f.attempts)
		text := fmt.Sprintf("Grok could not reach its model and is trying again (attempt %d).", p.Attempt)
		if p.Max > 0 {
			text = fmt.Sprintf("Grok could not reach its model and is trying again (attempt %d of %d).", p.Attempt, p.Max)
		}
		f.retried(s, session.ItemRunning, text, "warning")
	case p.Type == "failed":
		f.gaveUp(s, session.ItemFailed)
	default:
		f.proceeded(s)
	}
}

func (f *flavour) retried(s *acp.State, status, text, level string) {
	s.FinishText()
	s.Item(f.retrying, "", "notice", status, object{"text": text, "level": level})
}

// proceeded is called when the turn goes on: a model call that was being tried again worked.
func (f *flavour) proceeded(s *acp.State) {
	if f.retrying != "" {
		f.retried(s, session.ItemCompleted, fmt.Sprintf("Grok reached its model again after %d more tries.", f.attempts), "info")
		f.retrying, f.attempts = "", 0
	}
}

// gaveUp closes the notice of a model call that never worked.
func (f *flavour) gaveUp(s *acp.State, status string) {
	if f.retrying != "" {
		f.retried(s, status, fmt.Sprintf("Grok could not reach its model in %d more tries.", f.attempts), "warning")
		f.retrying, f.attempts = "", 0
	}
}

// A turn Grok starts by itself, when a background command or a sub-agent finishes, sends its
// updates under a prompt id of its own making: what woke it, "#", and the id Grok names it by
// as remote-turn-<id> when it says what it is running. It is the same kind of turn as one made
// of a steered message (steer.go), and is kept under that name. wakeTurn is that name, or "" for
// any other prompt id. What woke it may itself hold a "#", so the id is what follows the last.
// A turn that goes on with a goal is named the same way (goalTurn).
func wakeTurn(promptID string) string {
	i := strings.LastIndex(promptID, "#")
	if i < 0 || !(strings.HasPrefix(promptID, "task-completed-") || strings.HasPrefix(promptID, "subagent-completed-")) {
		return ""
	}
	return remoteTurn + promptID[i+1:]
}

// ownTurn is the name of the turn of Grok's own a prompt id is for, or "".
func ownTurn(promptID string) string {
	if strings.HasPrefix(promptID, remoteTurn) {
		return promptID
	}
	return cmp.Or(wakeTurn(promptID), goalTurn(promptID))
}

func (f *flavour) Update(s *acp.State, update, meta json.RawMessage) bool {
	var u struct {
		SessionUpdate string
		ToolCallID    string `json:"toolCallId"`
		CurrentModeID string `json:"currentModeId"`
	}
	var m struct {
		PromptID    string `json:"promptId"`
		TotalTokens int64  `json:"totalTokens"`
		Replay      bool   `json:"isReplay"`
	}
	_ = json.Unmarshal(update, &u)
	_ = json.Unmarshal(meta, &m)
	if m.Replay {
		return true
	}
	if id := ownTurn(m.PromptID); id != "" {
		if wakeTurn(m.PromptID) != "" {
			f.woke[id] = "work"
		} else if goalTurn(m.PromptID) != "" {
			f.woke[id] = "goal"
		}
		if !f.begin(s, id) {
			return true // said after the turn was over: it is not the next turn's
		}
	}
	f.showGoal(s) // what was said of the goal between turns
	switch u.SessionUpdate {
	case "user_message_chunk":
		return true // the person's own message, echoed
	case "config_option_update":
		return true // one change behind, like model_changed
	case "current_mode_update":
		// Grok also changes mode by itself: into plan when it chooses to, out when a plan is
		// approved or abandoned.
		f.mu.Lock()
		f.mode = cmp.Or(u.CurrentModeID, f.mode)
		f.mu.Unlock()
		return true
	case "available_commands_update":
		// Sent again after each tool call, with the size of the context beside it.
		f.context(s, m.TotalTokens)
	case "agent_message_chunk", "agent_thought_chunk":
		f.proceeded(s)
	case "tool_call_update":
		// What a background command has printed so far comes under its call's id, long after
		// the call was over. It is the task's output, not a call of the turn that is open now.
		if m.PromptID == "" && f.taskOutput(s, s.SessionID(), u.ToolCallID, update) {
			return true
		}
	}
	return false
}

// context reports how full the context is, when the model's window is known.
func (f *flavour) context(s *acp.State, used int64) {
	model := s.Option("model")
	f.mu.Lock()
	window := f.windows[model]
	if window == 0 {
		// A model id may carry options in brackets (grok-4.7[context=500k]).
		base, _, _ := strings.Cut(model, "[")
		window = f.windows[base]
	}
	f.mu.Unlock()
	if used > 0 && window > 0 {
		s.Send(session.AdapterEvent{Kind: session.EventMeta, ContextUsage: &session.ContextUsage{Used: used, Window: window}})
	}
}

// TurnEnding reads what Grok's answer to session/prompt says beyond the standard: usage and
// context size under _meta, why a turn was cancelled, and what kind of error ended it.
func (f *flavour) TurnEnding(s *acp.State, t *acp.Turn) {
	clear(f.calls)
	// A compaction or a retry still under way went with the turn.
	if f.compacting != "" {
		f.compacted(s, session.ItemInterrupted, 0, 0)
		f.compacting = ""
	}
	closed := session.ItemInterrupted
	if t.Status == session.TurnFailed {
		closed = session.ItemFailed
	}
	f.gaveUp(s, closed)
	t.Steered = f.turnOver()
	extra := f.extra
	f.extra = nil
	defer func() { t.Usage = sum(t.Usage, extra) }()
	var r struct {
		Meta struct {
			tokens
			Usage                *tokens
			TotalTokens          int64
			CancellationCategory string
		} `json:"_meta"`
	}
	if json.Unmarshal(t.Result, &r) == nil {
		u := &r.Meta.tokens
		if r.Meta.Usage != nil {
			u = r.Meta.Usage
		}
		if got := u.session(); got != nil {
			t.Usage = got
		}
		f.context(s, r.Meta.TotalTokens)
		// Declining an approval ends Grok's turn as cancelled. Nobody interrupted it and
		// nothing failed: the person said no, the call's item says declined, and the turn is over.
		if t.Status == session.TurnInterrupted && !t.Interrupted && r.Meta.CancellationCategory == "PermissionRejected" {
			t.Status = session.TurnCompleted
		}
	}
	if t.Error != nil && t.Status == session.TurnFailed {
		t.Failure = failure(t.Error)
	}
}

// tokens is a turn's token counts as Grok gives them.
type tokens struct {
	InputTokens, OutputTokens, CachedReadTokens, CacheCreationTokens, ReasoningTokens int64
}

// session is u as a turn's usage, or nil when Grok counted nothing.
func (u *tokens) session() *session.Usage {
	if u == nil || (u.InputTokens == 0 && u.OutputTokens == 0) {
		return nil
	}
	// Grok counts cached tokens in its input. A turn's input here is what was not read from or
	// written to the cache, as it is for Claude: clients add the three.
	return &session.Usage{Input: max(u.InputTokens-u.CachedReadTokens-u.CacheCreationTokens, 0), Output: u.OutputTokens,
		CacheRead: u.CachedReadTokens, CacheWrite: u.CacheCreationTokens, Reasoning: u.ReasoningTokens}
}

// failure classes the JSON-RPC error a turn ended with.
func failure(e *acp.RPCError) *session.Failure {
	var data struct {
		ErrorKind string `json:"error_kind"`
	}
	_ = json.Unmarshal(e.Data, &data)
	switch {
	case e.Code == -32003:
		// A limit reached, or a model the plan does not include. Grok gives no reset time.
		return &session.Failure{Class: "usage_limit", Message: message(e)}
	case e.Code == -32000:
		return signedOut()
	case data.ErrorKind == "http" || data.ErrorKind == "network":
		return &session.Failure{Class: "transport", Message: message(e)}
	}
	return &session.Failure{Class: "provider", Message: message(e)}
}
