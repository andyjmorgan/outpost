package antigravity

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpform"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type pending struct {
	id   json.RawMessage
	form *mcpform.Form
}
type tool struct {
	Kind, Name, Status, Output string
	ExitCode                   *int
	Input                      json.RawMessage
}
type content struct{ Type, Text string }
type update struct {
	AvailableCommands []struct {
		Name, Description string
		Input             struct{ Hint string }
	}
	SessionUpdate, ToolCallID, Title, Name, Kind, Status string
	Used, Size                                           int64
	Content                                              json.RawMessage
	RawInput, RawOutput                                  json.RawMessage
}

func (rt *runtime) receive(f frame) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var p struct {
		SessionID       string
		Update          update
		Mode, Message   string
		RequestedSchema json.RawMessage
	}
	if err := json.Unmarshal(f.Params, &p); err != nil {
		if len(f.ID) > 0 {
			rt.reply(object{"id": f.ID, "error": object{"code": -32602, "message": "Invalid parameters"}})
		}
		return
	}
	match := p.SessionID == rt.sid && rt.sid != ""
	if f.Method == "session/update" && len(f.ID) == 0 {
		if p.Update.SessionUpdate == "available_commands_update" && (match || rt.sid == "" && p.SessionID != "") {
			list := make([]session.ComposerCommand, 0, len(p.Update.AvailableCommands))
			for _, c := range p.Update.AvailableCommands {
				list = append(list, session.ComposerCommand{Token: "/" + c.Name, Description: c.Description, ArgumentHint: c.Input.Hint})
			}
			if match {
				rt.commands = list
			} else {
				// ACP may advertise before session/new, resume or fork returns its ID.
				if rt.pendingCommands == nil {
					rt.pendingCommands = make(map[string][]session.ComposerCommand)
				}
				rt.pendingCommands[p.SessionID] = list
			}
		} else if match {
			rt.update(p.Update)
		}
		return
	}
	if len(f.ID) == 0 {
		return
	}
	switch f.Method {
	case "session/request_permission":
		// With permissions skipped, any exceptional request still belongs to the user.
		// Until its option set is presented by Outpost, cancel it at the ACP boundary.
		rt.reply(object{"id": f.ID, "result": object{"outcome": object{"outcome": "cancelled"}}})
	case "elicitation/create":
		fm, ok := mcpform.Parse(p.RequestedSchema)
		if !ok || (p.Mode != "" && p.Mode != "form") || (p.SessionID != "" && !match) || len(rt.prompts) == 0 {
			rt.reply(object{"id": f.ID, "result": object{"action": "decline"}})
			return
		}
		key := string(f.ID)
		rt.questions[key] = pending{id: f.ID, form: fm}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: &session.RequestOpen{Key: key, Kind: "elicitation", Title: cmp.Or(p.Message, "Gemini has a question"), Answer: session.AnswerLive, Questions: fm.Questions, Options: []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}}})
	default:
		rt.reply(object{"id": f.ID, "error": object{"code": -32601, "message": "Unsupported ACP client method"}})
	}
}
func (rt *runtime) reply(o object) {
	if err := rt.write(o); err != nil {
		rt.kill()
	}
}
func (rt *runtime) Answer(key string, a session.Answer) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	p, ok := rt.questions[key]
	if !ok {
		return errors.New("Gemini question is no longer pending")
	}
	r := object{"action": a.Decision}
	switch a.Decision {
	case "accept":
		r["content"] = p.form.Content(a.Answers)
	case "decline", "cancel":
	default:
		return fmt.Errorf("unknown Gemini answer %q", a.Decision)
	}
	if err := rt.write(object{"id": p.id, "result": r}); err != nil {
		return err
	}
	delete(rt.questions, key)
	return nil
}
func (rt *runtime) update(u update) {
	switch u.SessionUpdate {
	case "usage_update":
		if u.Size > 0 && u.Used >= 0 {
			rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, ContextUsage: &session.ContextUsage{Window: u.Size, Used: u.Used}})
		}
	case "session_info_update":
		if u.Title != "" {
			rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, Title: &u.Title})
		}
	case "agent_message_chunk", "agent_thought_chunk":
		if len(rt.prompts) == 0 {
			return
		}
		var c content
		if json.Unmarshal(u.Content, &c) != nil || c.Type != "text" || c.Text == "" {
			return
		}
		kind := "assistant_message"
		if u.SessionUpdate == "agent_thought_chunk" {
			kind = "reasoning"
		}
		rt.appendText(kind, c.Text)
	case "tool_call", "tool_call_update":
		if len(rt.prompts) == 0 || u.ToolCallID == "" {
			return
		}
		rt.finishText()
		t := rt.tools[u.ToolCallID]
		if t == nil {
			t = &tool{Status: session.ItemRunning}
			rt.tools[u.ToolCallID] = t
		}
		t.Name = cmp.Or(u.Name, t.Name, u.Title, "Gemini tool")
		t.Kind = cmp.Or(u.Kind, t.Kind)
		if len(u.RawInput) > 0 {
			t.Input = u.RawInput
		}
		switch u.Status {
		case "completed":
			t.Status = session.ItemCompleted
		case "failed":
			t.Status = session.ItemFailed
		}
		if len(u.RawOutput) > 0 {
			t.Output = string(u.RawOutput)
			if t.Kind == "execute" {
				var result struct {
					Output   *string
					ExitCode *int `json:"exit_code"`
				}
				if json.Unmarshal(u.RawOutput, &result) == nil {
					if result.Output != nil {
						t.Output = *result.Output
					}
					t.ExitCode = result.ExitCode
				}
			}
		}
		var blocks []struct{ Content content }
		if json.Unmarshal(u.Content, &blocks) == nil {
			var parts []string
			for _, b := range blocks {
				if b.Content.Type == "text" {
					parts = append(parts, b.Content.Text)
				}
			}
			if len(parts) > 0 && (t.Kind != "execute" || t.Output == "") {
				t.Output = strings.Join(parts, "\n")
			}
		}
		out, cut := boundedTail(t.Output)
		if t.Kind == "execute" {
			var in struct{ CommandLine, Cwd, ToolSummary string }
			if json.Unmarshal(t.Input, &in) == nil && in.CommandLine != "" {
				if t.ExitCode != nil && *t.ExitCode != 0 {
					t.Status = session.ItemFailed
				}
				rt.item(u.ToolCallID, "command", t.Status, object{"command": in.CommandLine, "cwd": in.Cwd, "description": in.ToolSummary, "output": out, "outputTruncated": cut, "exitCode": t.ExitCode, "background": false})
				return
			}
		}
		var input any = t.Input
		if len(t.Input) > itemTextLimit {
			input = object{"omitted": true, "bytes": len(t.Input)}
		}
		rt.item(u.ToolCallID, "tool", t.Status, object{"name": t.Name, "input": input, "output": out, "isError": t.Status == session.ItemFailed})
	}
}

// Leave room for escaped JSON strings and the other fields of a persisted item.
const itemTextLimit = session.MaxItemBody / 12

func boundedTail(s string) (string, bool) {
	if len(s) <= itemTextLimit {
		return s, false
	}
	n := len(s) - itemTextLimit
	for !utf8.RuneStart(s[n]) {
		n++
	}
	return "…" + s[n:], true
}

// Split long assistant responses on UTF-8 boundaries so the session store
// retains all the text, even when the CLI sends it in a single large frame.
func (rt *runtime) appendText(kind, delta string) {
	if rt.textKind != kind {
		rt.finishText()
	}
	for len(delta) > 0 {
		if rt.textKey == "" {
			rt.textKey = wire.NewUUID()
			rt.textKind = kind
		}
		n := min(len(delta), itemTextLimit-len(rt.text))
		if n < len(delta) {
			for n > 0 && !utf8.RuneStart(delta[n]) {
				n--
			}
		}
		rt.text += delta[:n]
		delta = delta[n:]
		if len(delta) > 0 {
			rt.finishText()
			continue
		}
		rt.item(rt.textKey, kind, session.ItemRunning, object{"text": rt.text, "streaming": true})
	}
}
func (rt *runtime) item(key, kind, status string, body object) {
	raw, _ := json.Marshal(body)
	rt.out.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: kind, Status: status, Body: raw}})
}
func (rt *runtime) finishText() {
	if rt.textKey == "" {
		return
	}
	rt.item(rt.textKey, rt.textKind, session.ItemCompleted, object{"text": rt.text, "streaming": false})
	rt.textKey, rt.textKind, rt.text = "", "", ""
}

func (rt *runtime) ComposerCommands() ([]session.ComposerCommand, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.commands, nil
}

func (rt *runtime) HasSlashCommand(token string) bool {
	list, _ := rt.ComposerCommands()
	return session.HasCommand(list, token)
}
