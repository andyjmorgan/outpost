package pi

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// gatePrefix starts the title of the bridge's input dialog: the rest is the call, as JSON.
const gatePrefix = "outpost.gate/1 "

// pending is something Pi is waiting on the person for.
type pending struct {
	id   string // Pi's dialog id
	call string // the tool call a gate asks about; "" for another extension's dialog
	// answer is the response for the person's answer. cancelled is the one sent when nobody
	// will answer.
	answer    func(session.Answer) (acp.Object, error)
	cancelled acp.Object
	timer     *time.Timer
}

// ui takes an extension UI request: the bridge asking about a tool call, another extension's
// dialog, or something to show.
func (rt *runtime) ui(raw json.RawMessage) {
	var r struct {
		ID, Method, Title, Message, Placeholder, Prefill, NotifyType string
		Options                                                      []string
		Timeout                                                      int64
	}
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		return
	}
	switch r.Method {
	case "input":
		if body, ok := strings.CutPrefix(r.Title, gatePrefix); ok {
			rt.gate(r.ID, body)
			return
		}
		rt.dialog(r.ID, r.Method, r.Title, "", r.Placeholder, nil, r.Timeout)
	case "select":
		rt.dialog(r.ID, r.Method, r.Title, "", "", r.Options, r.Timeout)
	case "confirm":
		rt.dialog(r.ID, r.Method, r.Title, r.Message, "", nil, r.Timeout)
	case "editor":
		rt.dialog(r.ID, r.Method, r.Title, "", r.Prefill, nil, r.Timeout)
	case "notify":
		level := "info"
		if r.NotifyType == "warning" || r.NotifyType == "error" {
			level = "warning"
		}
		rt.notice(r.Message, level)
	case "setStatus", "setWidget", "setTitle", "set_editor_text":
	default:
		rt.unknown("extension ui "+r.Method, raw)
	}
}

// decision is the bridge's answer: anything but allow blocks the call.
func decision(allow bool, reason string) acp.Object {
	d := acp.Object{"decision": "allow"}
	if !allow {
		d = acp.Object{"decision": "deny", "reason": reason}
	}
	b, _ := json.Marshal(d)
	return acp.Object{"value": string(b)}
}

func (rt *runtime) respond(id string, r acp.Object) {
	r["type"], r["id"] = "extension_ui_response", id
	_ = rt.write(r)
}

// gate decides a tool call the bridge asks about: by the session's policy, or by asking.
func (rt *runtime) gate(id, body string) {
	var g call
	if json.Unmarshal([]byte(body), &g) != nil || g.ToolName == "" {
		rt.respond(id, decision(false, "Outpost could not read this tool call."))
		return
	}
	// A call asked about with no turn to show it in, or after the person stopped the turn,
	// would wait on nobody.
	if !rt.active || rt.interrupted {
		rt.respond(id, decision(false, "The turn is over."))
		return
	}
	t := rt.tools[g.ToolCallID]
	switch v, reason := decide(rt.config.Mode, rt.config.Plan, rt.cwd, rt.home(), g); v {
	case allow:
		rt.respond(id, decision(true, ""))
	case deny:
		rt.respond(id, decision(false, reason))
		if t != nil {
			t.outcome, t.reason = session.ItemBlocked, reason
		}
	default:
		key := "gate:" + id
		open := rt.permission(key, g)
		rt.requests[key] = &pending{id: id, call: g.ToolCallID, answer: func(a session.Answer) (acp.Object, error) {
			switch a.Decision {
			case "accept":
				return decision(true, ""), nil
			case "decline", "cancel":
				why := "The user declined this tool call."
				if a.Feedback != "" {
					why += " They said: " + a.Feedback
				}
				if t != nil {
					t.outcome, t.reason = session.ItemDeclined, why
				}
				return decision(false, why), nil
			}
			return nil, fmt.Errorf("unknown Pi answer %q", a.Decision)
		}, cancelled: decision(false, "The turn is over.")}
		rt.finishText()
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
	}
}

// permission is the request a tool call is put to the person as, shaped as the ACP harnesses'
// are so every client shows it.
func (rt *runtime) permission(key string, g call) *session.RequestOpen {
	open := &session.RequestOpen{Key: key, Answer: session.AnswerLive, Options: []session.Option{
		{Decision: "accept", Label: "Allow"}, {Decision: "decline", Label: "Deny"}, {Decision: "cancel", Label: "Deny and stop"}}}
	var in map[string]any
	_ = json.Unmarshal(g.Input, &in)
	detail := acp.Object{"tool": g.ToolName}
	if len(in) > 0 && len(g.Input) <= acp.TextLimit {
		detail["input"] = in
	}
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch {
	case g.core("bash", "powershell"):
		open.Kind, open.Title = "command", cmp.Or(str("command"), "Run a command")
		detail["command"] = str("command")
	case g.core("edit", "write"):
		open.Kind, open.Title = "file_change", "Change a file"
		detail["paths"] = []string{resolve(rt.cwd, rt.home(), str("path"))}
	default:
		open.Kind, open.Title = "tool", "Use "+g.ToolName
		if server, name, ok := mcpName(g.ToolName); ok {
			server = cmp.Or(rt.names[server], server)
			open.Title = "Use " + name
			detail["tool"], detail["server"] = name, server
		}
	}
	open.Detail, _ = json.Marshal(detail)
	return open
}

// dialog puts another extension's question to the person: select is a choice, confirm a yes
// or no, input and editor free text. Pi answers it by itself when its timeout passes.
func (rt *runtime) dialog(id, method, title, message, text string, options []string, timeout int64) {
	// A command an extension handles can ask before Pi takes the prompt: the turn opens for it.
	if !rt.active && rt.prompting {
		rt.begin()
		if rt.early != nil {
			close(rt.early)
			rt.early = nil
		}
	}
	if !rt.active || rt.interrupted {
		rt.respond(id, acp.Object{"cancelled": true})
		return
	}
	q := session.Question{ID: "q0", Text: cmp.Or(title, "Pi has a question")}
	switch method {
	case "select":
		for _, o := range options {
			q.Options = append(q.Options, session.QuestionOption{Label: o})
		}
	case "confirm":
		q.Options = []session.QuestionOption{{Label: "Yes"}, {Label: "No"}}
	case "editor":
		q.FreeText = true
		if text != "" {
			q.Default = []string{text}
		}
	default:
		q.FreeText = true
	}
	open := &session.RequestOpen{Key: "ask:" + id, Kind: "question", Title: "Pi has a question", Answer: session.AnswerLive,
		Questions: []session.Question{q}, Options: []session.Option{{Decision: "accept", Label: "Answer"}, {Decision: "decline", Label: "Skip"}}}
	if message != "" {
		open.Detail, _ = json.Marshal(acp.Object{"message": message})
	}
	p := &pending{id: id, cancelled: acp.Object{"cancelled": true}, answer: func(a session.Answer) (acp.Object, error) {
		switch a.Decision {
		case "accept":
		case "decline", "cancel":
			return acp.Object{"cancelled": true}, nil
		default:
			return nil, fmt.Errorf("unknown Pi answer %q", a.Decision)
		}
		given := a.Answers[q.ID]
		if len(given) == 0 {
			return acp.Object{"cancelled": true}, nil
		}
		if method == "confirm" {
			return acp.Object{"confirmed": given[0] == "Yes"}, nil
		}
		return acp.Object{"value": strings.Join(given, "\n")}, nil
	}}
	if timeout > 0 {
		key := open.Key
		p.timer = time.AfterFunc(time.Duration(timeout)*time.Millisecond, func() {
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if rt.requests[key] == p {
				delete(rt.requests, key)
				rt.out.Send(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: key, Outcome: session.RequestCancelled})
			}
		})
	}
	rt.requests[open.Key] = p
	rt.finishText()
	rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
}

// cancelRequests answers each open request as nobody saw it (a gate is refused with why, a
// dialog cancelled) and closes it for the person.
func (rt *runtime) cancelRequests(why string) {
	for key, p := range rt.requests {
		if p.timer != nil {
			p.timer.Stop()
		}
		r := p.cancelled
		if p.call != "" {
			r = decision(false, why)
		}
		rt.respond(p.id, r)
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: key, Outcome: session.RequestCancelled})
		delete(rt.requests, key)
	}
}

func (rt *runtime) Answer(key string, a session.Answer) error {
	rt.mu.Lock()
	p := rt.requests[key]
	if p == nil {
		rt.mu.Unlock()
		return errors.New("Pi request is no longer pending")
	}
	r, err := p.answer(a)
	if err != nil {
		rt.mu.Unlock()
		return err
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	delete(rt.requests, key)
	r["type"], r["id"] = "extension_ui_response", p.id
	err = rt.write(r)
	rt.mu.Unlock()
	if err == nil && a.Decision == "cancel" && p.call != "" {
		return rt.Interrupt()
	}
	return err
}
