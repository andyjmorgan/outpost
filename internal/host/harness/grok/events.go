package grok

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Notifications that need nothing done. The first group is Grok keeping its own apps' chrome up
// to date. prompt_complete repeats what the answer to session/prompt says, which is what ends
// the turn here.
var quietMethods = map[string]bool{
	"_x.ai/sessions/changed": true, "_x.ai/settings/update": true,
	"_x.ai/announcements/update": true, "_x.ai/mcp_initialized": true, "_x.ai/mcp/init_progress": true,
	"_x.ai/mcp/tools_changed": true, "_x.ai/agent_host/session_ended": true,
	"_x.ai/session/prompt_complete": true,

	// Not handled yet, and not unknown: a tool server's link and sign-in, then background
	// commands, sub-agents and the turns Grok starts by itself when they finish.
	"_x.ai/mcp/elicit_complete": true, "_x.ai/mcp/sign_in": true,
	"_x.ai/task_backgrounded": true, "_x.ai/task_completed": true, "_x.ai/monitor_event": true,
	"_x.ai/session/update": true,
}

// The kinds of _x.ai/session_notification that need nothing done. response_completed repeats
// usage the prompt's answer carries; the title comes as a standard session_info_update as well
// as session_summary_generated; model_changed reports the choice before the one just made, so
// the answer to session/set_config_option is what is believed; interaction_resolved and
// plan_executing follow an answer this client gave.
var quietKinds = map[string]bool{
	"response_started": true, "response_completed": true,
	"session_summary_generated": true, "last_turn_summary": true, "model_changed": true,
	"interaction_resolved": true, "hook_run_started": true, "hook_execution": true, "hooks_changed": true,

	// Not handled yet, and not unknown (see quietMethods).
	"hook_annotation": true, "retry_state": true, "auto_compact_started": true, "auto_compact_completed": true,
	"plan_executing": true, "background_tasks": true, "task_backgrounded": true, "task_completed": true,
	"monitor_event": true, "subagent_spawned": true, "subagent_finished": true,
}

func (f *flavour) Notification(s *acp.State, method string, params json.RawMessage) bool {
	// A sub-agent is a session of its own on the same connection, and says what its own queue
	// and turns are doing. None of that is this session's.
	var of struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &of)
	switch {
	case of.SessionID != "" && of.SessionID != s.SessionID():
		return true
	case quietMethods[method]:
		return true
	case method == "_x.ai/queue/changed":
		f.queued(s, params)
		return true
	case method == "_x.ai/session/interjection":
		f.interjected(params)
		return true
	case method != "_x.ai/session_notification":
		return false
	}
	var p struct {
		Update struct {
			SessionUpdate string
			PromptID      string `json:"prompt_id"`
			StopReason    string `json:"stop_reason"`
			Usage         *tokens
			Error         *acp.RPCError
		}
	}
	_ = json.Unmarshal(params, &p)
	switch u := p.Update; {
	case u.SessionUpdate == "turn_completed":
		// The answer to session/prompt says the same of a turn that has one. A turn Grok made
		// of a steered message has no other end.
		if strings.HasPrefix(u.PromptID, remoteTurn) {
			f.remoteEnded(s, u.PromptID, u.StopReason, u.Usage, u.Error)
		} else if id := wakeTurn(u.PromptID); id != "" {
			f.wakeEnded(s, id, u.StopReason, u.Usage, u.Error)
		}
	case !quietKinds[u.SessionUpdate]:
		s.Unknown("notification "+method+" "+u.SessionUpdate, params)
	}
	return true
}

// A turn Grok starts by itself, when a background command or a sub-agent finishes, sends its
// updates under a prompt id of its own making: what woke it, "#", and the id Grok names it by
// as remote-turn-<id> when it says what it is running. wakeTurn is that name, or "" for any
// other prompt id. What woke it may itself hold a "#", so the id is what follows the last.
func wakeTurn(promptID string) string {
	i := strings.LastIndex(promptID, "#")
	if i < 0 || !(strings.HasPrefix(promptID, "task-completed-") || strings.HasPrefix(promptID, "subagent-completed-")) {
		return ""
	}
	return remoteTurn + promptID[i+1:]
}

func (f *flavour) Update(s *acp.State, update, meta json.RawMessage) bool {
	var u struct {
		SessionUpdate string
		CurrentModeID string `json:"currentModeId"`
	}
	var m struct {
		PromptID    string `json:"promptId"`
		TotalTokens int64  `json:"totalTokens"`
	}
	_ = json.Unmarshal(update, &u)
	_ = json.Unmarshal(meta, &m)
	switch {
	case wakeTurn(m.PromptID) != "":
		// Wake turns are not shown yet. Dropped here, one that overlaps a turn the person
		// started cannot put its text and tool calls into that turn.
		return true
	case strings.HasPrefix(m.PromptID, remoteTurn):
		if !f.begin(s, m.PromptID) {
			return true // said after the turn was over: it is not the next turn's
		}
	}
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

// A sub-agent is a session of its own on the same connection. Its updates are not shown yet,
// and are never this session's.
func (f *flavour) ForeignUpdate(*acp.State, string, json.RawMessage) bool { return true }

// TurnEnding reads what Grok's answer to session/prompt says beyond the standard: usage and
// context size under _meta, why a turn was cancelled, and what kind of error ended it.
func (f *flavour) TurnEnding(s *acp.State, t *acp.Turn) {
	clear(f.calls)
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
		return &session.Failure{Class: "usage_limit", Message: said(e)}
	case e.Code == -32000:
		return signedOut()
	case data.ErrorKind == "http" || data.ErrorKind == "network":
		return &session.Failure{Class: "transport", Message: said(e)}
	}
	return &session.Failure{Class: "provider", Message: said(e)}
}
