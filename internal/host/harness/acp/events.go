package acp

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpform"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type pending struct {
	id        json.RawMessage
	kind      string // "elicitation" | "permission" | "extension"
	form      *mcpform.Form
	options   map[string]string                    // Outpost decision -> ACP optionId
	answer    func(session.Answer) (Object, error) // extension: the result for the person's answer
	cancelled Object                               // extension: the result when the turn ends first
	// owner is set for a request of work that outlives turns (a sub-agent in the background):
	// the end of a turn does not close it, the flavour does.
	owner string
}

// Tool is what the session/update stream has said so far about one tool call.
type Tool struct {
	Kind, Name, Title, Status, Output string
	ExitCode                          *int
	Input                             json.RawMessage
	Locations                         []string
	// Diffs are the file changes the call's content showed last. A later update whose content
	// has none (a failure's message, say) leaves them, so the call stays a file change.
	Diffs []Diff
}

// Diff is one file's change as a tool call's content gives it: the text before and after.
// Old is nil for a file that did not exist. The lines are where each text starts in its
// file, when the flavour knows; the protocol does not say.
type Diff struct {
	Path             string
	Old              *string `json:"oldText"`
	New              string  `json:"newText"`
	OldLine, NewLine int     `json:"-"`
}

// Changes is a file_change item's body for a call that showed diffs. failure is why the call
// failed, when it did. The changes share one allowance, so that a call with many large diffs
// still makes an item that can be kept.
func (t *Tool) Changes(failure string) Object {
	changes := make([]Object, 0, len(t.Diffs))
	left := changesLimit
	for _, d := range t.Diffs {
		kind, old := "update", ""
		if d.Old != nil {
			old = *d.Old
		}
		room := min(TextLimit, left)
		var diff string
		// A client draws an added or deleted file from its whole text, not from a diff. A file
		// that was there and empty is changed, not added.
		switch {
		case t.Kind == "delete":
			kind, diff = "delete", boundedHead(old, room)
		case d.Old == nil:
			kind, diff = "add", boundedHead(d.New, room)
		default:
			diff = unified(old, d.New, d.OldLine, d.NewLine, room)
		}
		left -= len(diff)
		changes = append(changes, Object{"path": d.Path, "kind": kind, "diff": diff})
	}
	body := Object{"changes": changes}
	if failure != "" {
		body["error"] = failure
	}
	return body
}

// All of one item's diffs together: half of what an item may hold, the rest being for JSON
// escaping and the item's other fields.
const changesLimit = session.MaxItemBody / 2

// boundedHead is s, or as many of its first whole lines as fit in limit bytes.
func boundedHead(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	if i := strings.LastIndexByte(s[:max(limit, 0)], '\n'); i >= 0 {
		return s[:i+1]
	}
	return ""
}

// What diff prints under a last line that does not end in a newline.
const noNewline = "\\ No newline at end of file\n"

// unified is one hunk taking old to new, with up to three unchanged lines either side, and no
// more than limit bytes of lines: a longer hunk is cut short and its header counts what is left,
// so it is still a hunk a client can draw. It is not a minimal diff: everything between the first
// and last changed line is replaced.
func unified(old, new string, oldLine, newLine, limit int) string {
	// The texts are often part of a file, so a last line without a newline is only marked when
	// the two sides differ in it: that is a change, and the only one a newline at the end makes.
	const open = "\x00"
	ragged := old != "" && new != "" && strings.HasSuffix(old, "\n") != strings.HasSuffix(new, "\n")
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		l := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		if ragged && !strings.HasSuffix(s, "\n") {
			l[len(l)-1] += open
		}
		return l
	}
	a, b := lines(old), lines(new)
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	if head == len(a) && head == len(b) {
		return ""
	}
	const context = 3
	from, after := max(head-context, 0), min(tail, context)
	var out strings.Builder
	oldN, newN := 0, 0
	full := false
	put := func(sign string, ls []string) {
		for _, l := range ls {
			text, mark := strings.CutSuffix(l, open)
			line := sign + text + "\n"
			if mark {
				line += noNewline
			}
			if full = full || out.Len()+len(line) > limit; full {
				return
			}
			out.WriteString(line)
			if sign != "+" {
				oldN++
			}
			if sign != "-" {
				newN++
			}
		}
	}
	put(" ", a[from:head])
	put("-", a[head:len(a)-tail])
	put("+", b[head:len(b)-tail])
	put(" ", a[len(a)-tail:len(a)-tail+after])
	start := func(line, n int) int {
		if n == 0 {
			return 0 // an empty side is numbered from nothing, as diff does
		}
		return max(line, 1) + from
	}
	return fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", start(oldLine, oldN), oldN, start(newLine, newN), newN) + out.String()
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
	ConfigOptions                                        []Selection `json:"configOptions"`
	Used, Size                                           int64
	Locations                                            []location
	Content                                              json.RawMessage
	RawInput, RawOutput                                  json.RawMessage
	Entries                                              []struct{ Content, Status string }
}

func (rt *Runtime) receive(f frame) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	st := &State{rt}
	// The flavour sees first whatever the agent asks or announces outside session/update: its
	// extensions' parameters need not fit the standard shapes decoded below.
	if len(f.ID) > 0 {
		if rt.flavour.Request(st, f.ID, f.Method, f.Params) {
			return
		}
	} else if f.Method != "session/update" && rt.flavour.Notification(st, f.Method, f.Params) {
		return
	}
	var p struct {
		SessionID       string
		Update          json.RawMessage
		ToolCall        update
		Options         []permissionOption
		Mode, Message   string
		RequestedSchema json.RawMessage
	}
	var u update
	if f.Method == "session/update" && len(f.ID) == 0 {
		// The flavour is offered an update as it arrived, before the standard fields are
		// decoded: an extension's update may reuse one of their names with another type.
		var head struct {
			SessionID string
			Update    json.RawMessage
			Meta      json.RawMessage `json:"_meta"`
		}
		if json.Unmarshal(f.Params, &head) != nil {
			return
		}
		var kind struct{ SessionUpdate string }
		_ = json.Unmarshal(head.Update, &kind)
		switch {
		case head.SessionID == rt.sid && rt.sid != "":
			if rt.flavour.Update(st, head.Update, head.Meta) {
				return
			}
		case rt.sid != "" && head.SessionID != "":
			// Another session on this connection, such as a sub-agent's. Its updates are the
			// flavour's to place; taking them as this session's would mix two conversations.
			if !rt.flavour.ForeignUpdate(st, head.SessionID, head.Update) {
				rt.unknown("foreign update "+kind.SessionUpdate, head.Update)
			}
			return
		}
		if len(head.Update) > 0 && json.Unmarshal(head.Update, &u) != nil {
			// Not one of the standard shapes, and the flavour did not want it.
			if head.SessionID == rt.sid && rt.sid != "" {
				rt.unknown("update "+kind.SessionUpdate, head.Update)
			}
			return
		}
	}
	err := json.Unmarshal(f.Params, &p)
	if err == nil && len(p.Update) > 0 && f.Method != "session/update" {
		err = json.Unmarshal(p.Update, &u)
	}
	if err != nil {
		if len(f.ID) > 0 {
			rt.reply(Object{"id": f.ID, "error": Object{"code": -32602, "message": "Invalid parameters"}})
		}
		return
	}
	match := p.SessionID == rt.sid && rt.sid != ""
	if f.Method == "session/update" && len(f.ID) == 0 {
		if u.SessionUpdate == "available_commands_update" && (match || rt.sid == "" && p.SessionID != "") {
			list := make([]session.ComposerCommand, 0, len(u.AvailableCommands))
			for _, c := range u.AvailableCommands {
				if slices.Contains(rt.cfg.SkipCommands, c.Name) {
					continue
				}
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
			rt.update(u, p.Update)
		}
		return
	}
	if len(f.ID) == 0 {
		rt.unknown("notification "+f.Method, f.Params)
		return
	}
	switch f.Method {
	case "session/request_permission":
		if (p.SessionID != "" && !match) || !rt.asking() {
			rt.reply(Object{"id": f.ID, "result": Object{"outcome": Object{"outcome": "cancelled"}}})
			return
		}
		key := string(f.ID)
		open, optionIDs := rt.permissionRequest(key, p.ToolCall, p.Options)
		rt.requests[key] = pending{id: f.ID, kind: "permission", options: optionIDs}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
	case "elicitation/create":
		fm, ok := mcpform.Parse(p.RequestedSchema)
		if !ok || (p.Mode != "" && p.Mode != "form") || (p.SessionID != "" && !match) || !rt.asking() {
			rt.reply(Object{"id": f.ID, "result": Object{"action": "decline"}})
			return
		}
		key := string(f.ID)
		rt.requests[key] = pending{id: f.ID, kind: "elicitation", form: fm}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: &session.RequestOpen{Key: key, Kind: "elicitation", Title: cmp.Or(p.Message, rt.cfg.Name+" has a question"), Answer: session.AnswerLive, Questions: fm.Questions, Options: []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}}})
	default:
		rt.unknown("request "+f.Method, f.Params)
		rt.reply(Object{"id": f.ID, "error": Object{"code": -32601, "message": "Unsupported ACP client method"}})
	}
}

func (rt *Runtime) permissionRequest(key string, tc update, opts []permissionOption) (*session.RequestOpen, map[string]string) {
	var prior *Tool
	if tc.ToolCallID != "" {
		prior = rt.tools.Get(tc.ToolCallID)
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
	detail := Object{}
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
		if len(in) > 0 && len(rawInput) <= TextLimit {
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
		if len(in) > 0 && len(rawInput) <= TextLimit {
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
			open.Title = "Allow " + rt.cfg.Name + " action"
		}
		if name != "" {
			detail["tool"] = name
		}
		if len(in) > 0 && len(rawInput) <= TextLimit {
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
func (rt *Runtime) reply(o Object) {
	if err := rt.write(o); err != nil {
		rt.kill()
	}
}
func (rt *Runtime) Answer(key string, a session.Answer) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	p, ok := rt.requests[key]
	if !ok {
		return errors.New(rt.cfg.Name + " request is no longer pending")
	}
	if p.kind == "extension" {
		result, err := p.answer(a)
		if err != nil {
			return err
		}
		if err := rt.write(Object{"id": p.id, "result": result}); err != nil {
			return err
		}
		delete(rt.requests, key)
		return nil
	}
	if p.kind == "permission" {
		var outcome Object
		cancelTurn := false
		switch a.Decision {
		case "accept", "accept_session":
			optID := p.options[a.Decision]
			if optID == "" {
				return fmt.Errorf("%s permission option %q was not offered", rt.cfg.Name, a.Decision)
			}
			outcome = Object{"outcome": "selected", "optionId": optID}
		case "decline":
			if optID := p.options["decline"]; optID != "" {
				outcome = Object{"outcome": "selected", "optionId": optID}
			} else {
				outcome = Object{"outcome": "cancelled"}
			}
		case "cancel":
			outcome = Object{"outcome": "cancelled"}
			cancelTurn = true
		default:
			return fmt.Errorf("unknown %s answer %q", rt.cfg.Name, a.Decision)
		}
		if err := rt.write(Object{"id": p.id, "result": Object{"outcome": outcome}}); err != nil {
			return err
		}
		delete(rt.requests, key)
		if cancelTurn && p.owner == "" && rt.active() {
			if err := rt.write(Object{"method": "session/cancel", "params": Object{"sessionId": rt.sid}}); err != nil {
				return err
			}
			rt.turnStatus, rt.interrupted = session.TurnInterrupted, true
		}
		return nil
	}
	r := Object{"action": a.Decision}
	switch a.Decision {
	case "accept":
		r["content"] = p.form.Content(a.Answers)
	case "decline", "cancel":
	default:
		return fmt.Errorf("unknown %s answer %q", rt.cfg.Name, a.Decision)
	}
	if err := rt.write(Object{"id": p.id, "result": r}); err != nil {
		return err
	}
	delete(rt.requests, key)
	return nil
}
func (rt *Runtime) update(u update, raw json.RawMessage) {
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
	case "plan":
		// The agent's to-do list, whole each time. One item a turn holds the latest.
		if !rt.active() {
			return
		}
		rt.finishText()
		if rt.planKey == "" {
			rt.planKey = "plan:" + wire.NewUUID()
		}
		steps := make([]Object, 0, len(u.Entries))
		status := session.ItemCompleted
		for _, e := range u.Entries {
			if e.Status != "in_progress" && e.Status != "completed" {
				e.Status = "pending"
			}
			if e.Status != "completed" {
				status = session.ItemRunning
			}
			steps = append(steps, Object{"text": e.Content, "status": e.Status})
		}
		rt.item(rt.planKey, "plan", status, Object{"steps": steps})
	case "agent_message_chunk", "agent_thought_chunk":
		if !rt.active() {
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
		if !rt.active() || u.ToolCallID == "" {
			return
		}
		rt.finishText()
		t := rt.tools.Open(u.ToolCallID)
		t.merge(u, rt.cfg.Name+" tool")
		rt.reportTool(u.ToolCallID, t, raw)
	default:
		rt.unknown("update "+u.SessionUpdate, raw)
	}
}

// Update takes in a tool_call or tool_call_update for a call the flavour keeps itself, such as
// one in a sub-agent's session, the way this package takes in the session's own.
func (t *Tool) Update(raw json.RawMessage) {
	var u update
	if json.Unmarshal(raw, &u) == nil {
		t.merge(u, "tool")
	}
}

// merge adds what one update says of the call to what is known of it.
func (t *Tool) merge(u update, unnamed string) {
	t.Name = cmp.Or(u.Name, t.Name, u.Title, unnamed)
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
	var blocks []struct {
		Type string
		Diff
		Content content
	}
	if json.Unmarshal(u.Content, &blocks) == nil {
		var parts []string
		var diffs []Diff
		for _, b := range blocks {
			if b.Type == "diff" && b.Path != "" {
				diffs = append(diffs, b.Diff)
			}
			if b.Content.Type == "text" {
				parts = append(parts, b.Content.Text)
			}
		}
		if len(parts) > 0 && (t.Kind != "execute" || t.Output == "") {
			t.Output = strings.Join(parts, "\n")
		}
		if len(diffs) > 0 {
			t.Diffs = diffs
		}
	}
}

// reportTool reports a tool call as it now stands: the flavour's item for it, or else the
// standard one.
func (rt *Runtime) reportTool(id string, t *Tool, raw json.RawMessage) {
	if rt.flavour.ToolCall(&State{rt}, id, t, raw) {
		return
	}
	out, cut := Tail(t.Output)
	if len(t.Diffs) > 0 {
		failure := ""
		if t.Status == session.ItemFailed {
			failure = out
		}
		rt.item(id, "file_change", t.Status, t.Changes(failure))
		return
	}
	if t.Kind == "execute" {
		var in struct{ CommandLine, Cwd, ToolSummary string }
		if json.Unmarshal(t.Input, &in) == nil && in.CommandLine != "" {
			if t.ExitCode != nil && *t.ExitCode != 0 {
				t.Status = session.ItemFailed
			}
			rt.item(id, "command", t.Status, Object{"command": in.CommandLine, "cwd": in.Cwd, "description": in.ToolSummary, "output": out, "outputTruncated": cut, "exitCode": t.ExitCode, "background": false})
			return
		}
	}
	rt.item(id, "tool", t.Status, Object{"name": t.Name, "input": BoundedInput(t.Input), "output": out, "isError": t.Status == session.ItemFailed})
}

// closeTools settles each tool call of the turn that the agent never finished reporting.
func (rt *Runtime) closeTools(turn string) {
	rt.tools.Close(turn == session.TurnCompleted, func(id string, t *Tool) { rt.reportTool(id, t, nil) })
}

// Tools is the tool calls of one turn, or of one sub-agent that a flavour keeps, in the order
// they were first seen. The zero value is ready to use.
type Tools struct {
	calls map[string]*Tool
	order []string
}

// Get is the call id, or nil when nothing has been said of it.
func (ts *Tools) Get(id string) *Tool { return ts.calls[id] }

// Open is the call id, opened as running if it was not known: an update for a call never
// announced (one that failed validation, say) opens it.
func (ts *Tools) Open(id string) *Tool {
	t := ts.calls[id]
	if t == nil {
		if ts.calls == nil {
			ts.calls = map[string]*Tool{}
		}
		t = &Tool{Status: session.ItemRunning}
		ts.calls[id] = t
		ts.order = append(ts.order, id)
	}
	return t
}

// Close settles each call the agent never finished reporting, and gives it to report: one cut
// off by an interrupt, or refused without a word, gets no last update. completed says whether
// what the calls were made in (a turn, a sub-agent) completed: a call left open then did not
// produce a result, so it failed. Otherwise it was cut off with it.
func (ts *Tools) Close(completed bool, report func(id string, t *Tool)) {
	status := session.ItemInterrupted
	if completed {
		status = session.ItemFailed
	}
	for _, id := range ts.order {
		if t := ts.calls[id]; t.Status == session.ItemRunning {
			t.Status = status
			report(id, t)
		}
	}
}

// unknown reports a message this code has no mapping for (the shape flywheel).
func (rt *Runtime) unknown(where string, raw json.RawMessage) {
	if rt.cfg.OnUnknown == nil {
		return
	}
	if rt.cfg.Report != "" {
		where = rt.cfg.Report + " " + where
	}
	rt.cfg.OnUnknown(where, raw)
}

// TextLimit is the most text one field of an item holds. It leaves room for escaped JSON
// strings and the other fields of a persisted item.
const TextLimit = session.MaxItemBody / 12

// Tail is s, or the end of it that fits an item, which is where a command's result is, and
// whether it was cut.
func Tail(s string) (string, bool) {
	if len(s) <= TextLimit {
		return s, false
	}
	n := len(s) - TextLimit
	for !utf8.RuneStart(s[n]) {
		n++
	}
	return "…" + s[n:], true
}

// BoundedInput is a tool's input, or a note of its size when it is too big to keep. Input
// that is JSON already is measured as it came.
func BoundedInput(input any) any {
	raw, ok := input.(json.RawMessage)
	if !ok {
		raw, _ = json.Marshal(input)
	}
	if len(raw) > TextLimit {
		return Object{"omitted": true, "bytes": len(raw)}
	}
	return input
}

// Text is a message or reasoning as it is streamed: the session's own, or a sub-agent's that a
// flavour keeps. The zero value is ready to use.
type Text struct {
	// Parent is the item the text's items go under, when it is not the session's own.
	Parent          string
	key, kind, text string
}

// Append adds delta to the item being written, and reports it. A change of kind starts a new
// item. Long text is split on UTF-8 boundaries into items that can each be kept, so the session
// store retains all of it, even when the CLI sends it in a single large frame.
func (t *Text) Append(s *State, kind, delta string) {
	if t.kind != kind {
		t.Finish(s)
	}
	for len(delta) > 0 {
		if t.key == "" {
			t.key, t.kind = wire.NewUUID(), kind
		}
		n := min(len(delta), TextLimit-len(t.text))
		if n < len(delta) {
			for n > 0 && !utf8.RuneStart(delta[n]) {
				n--
			}
		}
		t.text += delta[:n]
		delta = delta[n:]
		if len(delta) > 0 {
			t.Finish(s)
			continue
		}
		s.Item(t.key, t.Parent, kind, session.ItemRunning, Object{"text": t.text, "streaming": true})
	}
}

// Finish completes the item being written, if there is one.
func (t *Text) Finish(s *State) {
	if t.key == "" {
		return
	}
	s.Item(t.key, t.Parent, t.kind, session.ItemCompleted, Object{"text": t.text, "streaming": false})
	t.key, t.kind, t.text = "", "", ""
}

func (rt *Runtime) item(key, kind, status string, body Object) {
	(&State{rt}).Item(key, "", kind, status, body)
}
func (rt *Runtime) appendText(kind, delta string) { rt.text.Append(&State{rt}, kind, delta) }
func (rt *Runtime) finishText()                   { rt.text.Finish(&State{rt}) }

func (rt *Runtime) ComposerCommands() ([]session.ComposerCommand, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.commands, nil
}

func (rt *Runtime) HasSlashCommand(token string) bool {
	list, _ := rt.ComposerCommands()
	return session.HasCommand(list, token)
}
