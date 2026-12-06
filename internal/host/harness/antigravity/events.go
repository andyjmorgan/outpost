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
	id      json.RawMessage
	kind    string // "elicitation" | "permission"
	form    *mcpform.Form
	options map[string]string // Outpost decision -> ACP optionId
}
type tool struct {
	Kind, Name, Title, Status, Output string
	ExitCode                          *int
	Input                             json.RawMessage
	Locations                         []string
}
type location struct{ Path string }
type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}
type content struct{ Type, Text string }
type update struct {
	AvailableCommands []struct {
		Name, Description string
		Input             struct{ Hint string }
	}
	SessionUpdate, ToolCallID, Title, Name, Kind, Status string
	CurrentModeID                                        string      `json:"currentModeId"`
	ConfigOptions                                        []selection `json:"configOptions"`
	Used, Size                                           int64
	Locations                                            []location
	Content                                              json.RawMessage
	RawInput, RawOutput                                  json.RawMessage
}

func (rt *runtime) receive(f frame) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var p struct {
		SessionID       string
		Update          update
		ToolCall        update
		Options         []permissionOption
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
		if (p.SessionID != "" && !match) || len(rt.prompts) == 0 {
			rt.reply(object{"id": f.ID, "result": object{"outcome": object{"outcome": "cancelled"}}})
			return
		}
		key := string(f.ID)
		open, optionIDs := rt.permissionRequest(key, p.ToolCall, p.Options)
		rt.requests[key] = pending{id: f.ID, kind: "permission", options: optionIDs}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
	case "elicitation/create":
		fm, ok := mcpform.Parse(p.RequestedSchema)
		if !ok || (p.Mode != "" && p.Mode != "form") || (p.SessionID != "" && !match) || len(rt.prompts) == 0 {
			rt.reply(object{"id": f.ID, "result": object{"action": "decline"}})
			return
		}
		key := string(f.ID)
		rt.requests[key] = pending{id: f.ID, kind: "elicitation", form: fm}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: &session.RequestOpen{Key: key, Kind: "elicitation", Title: cmp.Or(p.Message, "Gemini has a question"), Answer: session.AnswerLive, Questions: fm.Questions, Options: []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}}})
	default:
		rt.reply(object{"id": f.ID, "error": object{"code": -32601, "message": "Unsupported ACP client method"}})
	}
}

func (rt *runtime) permissionRequest(key string, tc update, opts []permissionOption) (*session.RequestOpen, map[string]string) {
	var prior *tool
	if tc.ToolCallID != "" && rt.tools != nil {
		prior = rt.tools[tc.ToolCallID]
	}
	kind, name, title := tc.Kind, tc.Name, tc.Title
	rawInput := tc.RawInput
	if prior != nil {
		kind = cmp.Or(kind, prior.Kind)
		name = cmp.Or(name, prior.Name)
		title = cmp.Or(title, prior.Title)
		if len(rawInput) == 0 {
			rawInput = prior.Input
		}
	}
	var in map[string]any
	if len(rawInput) > 0 {
		_ = json.Unmarshal(rawInput, &in)
	}
	var paths []string
	seenPath := map[string]bool{}
	addPath := func(s string) {
		if s != "" && !seenPath[s] {
			seenPath[s] = true
			paths = append(paths, s)
		}
	}
	for _, loc := range tc.Locations {
		addPath(loc.Path)
	}
	if prior != nil {
		for _, loc := range prior.Locations {
			addPath(loc)
		}
	}
	var textParts []string
	var blocks []struct {
		Type    string
		Path    string
		Content content
	}
	if json.Unmarshal(tc.Content, &blocks) == nil {
		for _, b := range blocks {
			if b.Type == "diff" {
				addPath(b.Path)
			}
			if b.Content.Type == "text" && b.Content.Text != "" {
				textParts = append(textParts, b.Content.Text)
			}
		}
	}
	strField := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := in[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	for _, k := range []string{"Path", "path", "file_path", "TargetFile", "AbsolutePath", "DestinationPath"} {
		addPath(strField(k))
	}
	open := &session.RequestOpen{Key: key, Answer: session.AnswerLive}
	detail := object{}
	switch kind {
	case "execute":
		open.Kind = "command"
		open.Title = cmp.Or(title, "Run a command")
		cmd := cmp.Or(strField("CommandLine", "command"), title)
		detail["command"] = cmd
		if cwd := strField("Cwd", "cwd"); cwd != "" {
			detail["cwd"] = cwd
		}
		if name != "" {
			detail["tool"] = name
		}
		if len(in) > 0 && len(rawInput) <= itemTextLimit {
			detail["input"] = in
		}
	case "edit", "delete", "move":
		open.Kind = "file_change"
		open.Title = title
		if open.Title == "" {
			if len(paths) > 1 {
				open.Title = fmt.Sprintf("Change %d files", len(paths))
			} else {
				open.Title = "Change a file"
			}
		}
		if paths == nil {
			paths = []string{}
		}
		detail["paths"] = paths
		if name != "" {
			detail["tool"] = name
		}
		if len(in) > 0 && len(rawInput) <= itemTextLimit {
			detail["input"] = in
		}
	case "switch_mode":
		open.Kind = "plan"
		open.Title = cmp.Or(title, "Approve the plan")
		detail["plan"] = strings.Join(textParts, "\n")
		if name != "" {
			detail["tool"] = name
		}
	default:
		open.Kind = "tool"
		switch {
		case title != "":
			open.Title = title
		case name != "":
			open.Title = "Use " + name
		default:
			open.Title = "Allow Gemini action"
		}
		if name != "" {
			detail["tool"] = name
		}
		if len(in) > 0 && len(rawInput) <= itemTextLimit {
			detail["input"] = in
		}
		if len(textParts) > 0 {
			detail["message"] = strings.Join(textParts, "\n")
		} else if len(paths) > 0 && len(in) == 0 {
			detail["message"] = strings.Join(paths, "\n")
		}
	}
	optionIDs := map[string]string{}
	var allowOnce, allowAlways, rejectOnce, rejectAlways *permissionOption
	for i := range opts {
		o := &opts[i]
		if o.OptionID == "" {
			continue
		}
		switch o.Kind {
		case "allow_once":
			if allowOnce == nil {
				allowOnce = o
			}
		case "allow_always":
			if allowAlways == nil {
				allowAlways = o
			}
		case "reject_once":
			if rejectOnce == nil {
				rejectOnce = o
			}
		case "reject_always":
			if rejectAlways == nil {
				rejectAlways = o
			}
		}
	}
	if allowOnce != nil {
		optionIDs["accept"] = allowOnce.OptionID
		open.Options = append(open.Options, session.Option{Decision: "accept", Label: cmp.Or(allowOnce.Name, "Allow")})
	}
	if allowAlways != nil {
		optionIDs["accept_session"] = allowAlways.OptionID
		open.Options = append(open.Options, session.Option{Decision: "accept_session", Label: cmp.Or(allowAlways.Name, "Allow for this session")})
	}
	if reject := rejectOnce; reject != nil {
		optionIDs["decline"] = reject.OptionID
		open.Options = append(open.Options, session.Option{Decision: "decline", Label: cmp.Or(reject.Name, "Deny")})
	} else if rejectAlways != nil {
		optionIDs["decline"] = rejectAlways.OptionID
		open.Options = append(open.Options, session.Option{Decision: "decline", Label: cmp.Or(rejectAlways.Name, "Deny")})
	} else {
		open.Options = append(open.Options, session.Option{Decision: "decline", Label: "Deny"})
	}
	open.Options = append(open.Options, session.Option{Decision: "cancel", Label: "Deny and stop"})
	open.Detail, _ = json.Marshal(detail)
	return open, optionIDs
}
func (rt *runtime) reply(o object) {
	if err := rt.write(o); err != nil {
		rt.kill()
	}
}
func (rt *runtime) Answer(key string, a session.Answer) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	p, ok := rt.requests[key]
	if !ok {
		return errors.New("Gemini request is no longer pending")
	}
	if p.kind == "permission" {
		var outcome object
		cancelTurn := false
		switch a.Decision {
		case "accept", "accept_session":
			optID := p.options[a.Decision]
			if optID == "" {
				return fmt.Errorf("Gemini permission option %q was not offered", a.Decision)
			}
			outcome = object{"outcome": "selected", "optionId": optID}
		case "decline":
			if optID := p.options["decline"]; optID != "" {
				outcome = object{"outcome": "selected", "optionId": optID}
			} else {
				outcome = object{"outcome": "cancelled"}
			}
		case "cancel":
			outcome = object{"outcome": "cancelled"}
			cancelTurn = true
		default:
			return fmt.Errorf("unknown Gemini answer %q", a.Decision)
		}
		if err := rt.write(object{"id": p.id, "result": object{"outcome": outcome}}); err != nil {
			return err
		}
		delete(rt.requests, key)
		if cancelTurn && len(rt.prompts) > 0 {
			if err := rt.write(object{"method": "session/cancel", "params": object{"sessionId": rt.sid}}); err != nil {
				return err
			}
			rt.turnStatus = session.TurnInterrupted
		}
		return nil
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
	delete(rt.requests, key)
	return nil
}
func (rt *runtime) update(u update) {
	switch u.SessionUpdate {
	case "current_mode_update":
		if u.CurrentModeID != "" {
			if rt.current == nil {
				rt.current = map[string]string{}
			}
			rt.current["mode"] = u.CurrentModeID
		}
	case "config_option_update":
		if len(u.ConfigOptions) > 0 {
			rt.current = values(u.ConfigOptions)
		}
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
		t.Title = cmp.Or(u.Title, t.Title)
		t.Kind = cmp.Or(u.Kind, t.Kind)
		if len(u.Locations) > 0 {
			t.Locations = make([]string, 0, len(u.Locations))
			for _, loc := range u.Locations {
				if loc.Path != "" {
					t.Locations = append(t.Locations, loc.Path)
				}
			}
		}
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
