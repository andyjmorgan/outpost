package grok

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Requests Grok makes with its own extensions. They are not shown yet, and a request with no
// answer holds its turn for ever, so each is given the answer that is safest for a person who
// cannot see it, with a notice of what happened.
var unshown = map[string]struct {
	result object
	notice string
}{
	// The question goes unanswered; Grok carries on without the answer.
	"_x.ai/ask_user_question": {object{"outcome": "cancelled"}, "Grok asked a question that Outpost cannot show yet. It was told there was no answer."},
	// Approving would let a plan nobody read be built. Asking for a revision has Grok present it
	// again in the same turn, for ever. Abandoning builds nothing, ends the turn and leaves plan
	// mode; the next turn goes back into it if the session is still set to plan.
	"_x.ai/exit_plan_mode": {object{"outcome": "abandoned"}, "Grok presented a plan for approval, which Outpost cannot show yet. The plan was not approved and nothing was built. Send a message to carry on."},
	"_x.ai/mcp/elicit":     {object{"outcome": "cancel"}, "A tool server asked for input that Outpost cannot show for Grok yet. The request was cancelled."},
}

func (f *flavour) Request(s *acp.State, id json.RawMessage, method string, params json.RawMessage) bool {
	r, ok := unshown[method]
	if !ok {
		return false
	}
	s.Reply(id, r.result)
	// A sub-agent's request, or one made with no turn open, is answered the same way. The notice
	// belongs to a turn of this session, and is not put into one that did not ask.
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &p)
	if !s.Active() || (p.SessionID != "" && p.SessionID != s.SessionID()) {
		return true
	}
	s.FinishText()
	body, _ := json.Marshal(object{"text": r.notice, "level": "warning"})
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "notice:" + wire.NewUUID(), Type: "notice", Status: session.ItemCompleted, Body: body}})
	return true
}

// Notifications that need nothing done. The first group is Grok keeping its own apps' chrome up
// to date. prompt_complete repeats what the answer to session/prompt says, which is what ends
// the turn here.
var quietMethods = map[string]bool{
	"_x.ai/queue/changed": true, "_x.ai/sessions/changed": true, "_x.ai/settings/update": true,
	"_x.ai/announcements/update": true, "_x.ai/mcp_initialized": true, "_x.ai/mcp/init_progress": true,
	"_x.ai/mcp/tools_changed": true, "_x.ai/agent_host/session_ended": true,
	"_x.ai/session/prompt_complete": true,

	// Not handled yet, and not unknown: steering and MCP requests, then background commands,
	// sub-agents and the turns Grok starts by itself when they finish.
	"_x.ai/session/interjection": true, "_x.ai/mcp/elicit_complete": true, "_x.ai/mcp/sign_in": true,
	"_x.ai/task_backgrounded": true, "_x.ai/task_completed": true, "_x.ai/monitor_event": true,
	"_x.ai/session/update": true,
}

// The kinds of _x.ai/session_notification that need nothing done. turn_completed and
// response_completed repeat usage the prompt's answer carries; the title comes as a standard
// session_info_update as well as session_summary_generated; model_changed reports the choice
// before the one just made, so the answer to session/set_config_option is what is believed.
var quietKinds = map[string]bool{
	"turn_completed": true, "response_started": true, "response_completed": true,
	"session_summary_generated": true, "last_turn_summary": true, "model_changed": true,
	"interaction_resolved": true, "hook_run_started": true, "hook_execution": true, "hooks_changed": true,

	// Not handled yet, and not unknown (see quietMethods).
	"hook_annotation": true, "retry_state": true, "auto_compact_started": true, "auto_compact_completed": true,
	"plan_executing": true, "background_tasks": true, "task_backgrounded": true, "task_completed": true,
	"monitor_event": true, "subagent_spawned": true, "subagent_finished": true,
}

func (f *flavour) Notification(s *acp.State, method string, params json.RawMessage) bool {
	if quietMethods[method] {
		return true
	}
	if method != "_x.ai/session_notification" {
		return false
	}
	var p struct {
		Update struct{ SessionUpdate string }
	}
	_ = json.Unmarshal(params, &p)
	if !quietKinds[p.Update.SessionUpdate] {
		s.Unknown("notification "+method+" "+p.Update.SessionUpdate, params)
	}
	return true
}

// A turn Grok starts by itself, when a background command or a sub-agent finishes, sends its
// updates under a prompt id of its own making.
func wakeTurn(promptID string) bool {
	for _, prefix := range []string{"task-completed-", "subagent-completed-", "remote-turn-"} {
		if strings.HasPrefix(promptID, prefix) {
			return true
		}
	}
	return false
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
	if wakeTurn(m.PromptID) {
		// Wake turns are not shown yet. Dropped here, one that overlaps a turn the person
		// started cannot put its text and tool calls into that turn.
		return true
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
	type usage struct {
		InputTokens, OutputTokens, CachedReadTokens, CacheCreationTokens, ReasoningTokens int64
	}
	var r struct {
		Meta struct {
			usage
			Usage                *usage
			TotalTokens          int64
			CancellationCategory string
		} `json:"_meta"`
	}
	if json.Unmarshal(t.Result, &r) == nil {
		u := &r.Meta.usage
		if r.Meta.Usage != nil {
			u = r.Meta.Usage
		}
		if u.InputTokens > 0 || u.OutputTokens > 0 {
			// Grok counts cached tokens in its input. A turn's input here is what was not
			// read from or written to the cache, as it is for Claude: clients add the three.
			t.Usage = &session.Usage{Input: max(u.InputTokens-u.CachedReadTokens-u.CacheCreationTokens, 0), Output: u.OutputTokens,
				CacheRead: u.CachedReadTokens, CacheWrite: u.CacheCreationTokens, Reasoning: u.ReasoningTokens}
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
