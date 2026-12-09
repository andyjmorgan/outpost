package grok

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// call is what the flavour keeps of one tool call. Grok says what a call is in pieces: the
// first update has the tool's name and its input, the last often only a status and an output.
type call struct {
	name  string         // Grok's own name for the tool (run_terminal_command)
	sure  bool           // name is what Grok said, not a guess from the title or the ACP kind
	label string         // what Grok calls it for people (Run Command)
	input map[string]any // the fields of every rawInput so far
	text  string         // the text of the content shown last
	why   string         // the text that came with the failure
	out   json.RawMessage
	ended bool // out came with the update that ended the call, so its exit code is the real one
	// notRun is why a call that failed never ran: "rejected" when the person declined it.
	notRun  string
	counted bool // among its sub-agent's tool calls
	hidden  bool // not shown: the to-do list's own call, a search of the tool catalogue
}

// variants is the tool behind each rawInput.variant, for an update that does not name it.
var variants = map[string]string{
	"Bash": "run_terminal_command", "SearchReplace": "search_replace", "Write": "write",
	"ReadFile": "read_file", "ListDir": "glob", "GrepSearch": "grep", "WebSearch": "web_search",
	"MCPTool": "use_tool", "SearchTool": "search_tool", "Todo": "todo_write",
}

// kinds is the tool an ACP kind most likely is, when nothing better says.
var kinds = map[string]string{"execute": "run_terminal_command", "edit": "search_replace", "delete": "Delete", "fetch": "web_fetch"}

// itemKey is the item key for one of Grok's tool call ids. An id is two parts with a newline
// between them. A key with a control character in it is one log line or header away from a
// fault, so the newline is not kept; and two ids never make one key.
func itemKey(id string) string { return keyEscaper.Replace(id) }

var keyEscaper = strings.NewReplacer("%", "%25", "\n", "%0A")

// ToolCall reports every Grok tool call itself: what a call is comes from Grok's own name for
// it (_meta["x.ai/tool"].name), which the standard fields do not carry.
func (f *flavour) ToolCall(s *acp.State, id string, t *acp.Tool, update json.RawMessage) bool {
	f.proceeded(s)
	f.tool(s, f.calls, "", id, t, update)
	return true
}

// tool reports one tool call as it now stands: the session's own, or a sub-agent's, whose
// items go under parent, the sub-agent's own item. calls is where that session's are kept.
func (f *flavour) tool(s *acp.State, calls map[string]*call, parent, id string, t *acp.Tool, update json.RawMessage) {
	c := calls[id]
	if c == nil {
		c = &call{input: map[string]any{}}
		calls[id] = c
		// A call is announced with the tool's bare name as its title, before the readable one.
		if update != nil && t.Kind == "" && !strings.ContainsAny(t.Title, " `") {
			c.name = t.Title
		}
	}
	var u struct {
		Status    string
		RawInput  map[string]any
		RawOutput json.RawMessage
		Content   []struct {
			Type    string
			Content struct{ Type, Text string }
			Meta    struct {
				OldLine int `json:"old_line"`
				NewLine int `json:"new_line"`
				Details []struct {
					OldLine int `json:"old_line"`
					NewLine int `json:"new_line"`
				}
			} `json:"_meta"`
		}
		Meta struct {
			Tool       struct{ Name, Label string } `json:"x.ai/tool"`
			ToolNotRun string                       `json:"toolNotRun"`
		} `json:"_meta"`
	}
	if update != nil {
		_ = json.Unmarshal(update, &u)
	}
	variant, _ := u.RawInput["variant"].(string)
	delete(u.RawInput, "variant")
	for k, v := range u.RawInput {
		if v != nil {
			c.input[k] = v
		}
	}
	// What Grok first says the tool is stands: the last update of a call often names none.
	if known := cmp.Or(u.Meta.Tool.Name, variants[variant]); known != "" && !c.sure {
		c.name, c.sure = known, true
	}
	c.name = cmp.Or(c.name, kinds[t.Kind])
	c.label = cmp.Or(u.Meta.Tool.Label, c.label)
	c.notRun = cmp.Or(u.Meta.ToolNotRun, c.notRun)
	if len(u.RawOutput) > 0 {
		c.out = u.RawOutput
		// Only the update that ends a call says how it ended. A turn can close a call that never
		// had one.
		c.ended = u.Status == "completed" || u.Status == "failed"
	}
	var parts []string
	diffs := 0
	for _, b := range u.Content {
		if b.Content.Type == "text" {
			parts = append(parts, b.Content.Text)
		}
		if b.Type == "diff" {
			// Where the texts start in the file is Grok's to say; the protocol has no field.
			if diffs < len(t.Diffs) {
				old, new := b.Meta.OldLine, b.Meta.NewLine
				if old == 0 && len(b.Meta.Details) > 0 {
					old, new = b.Meta.Details[0].OldLine, b.Meta.Details[0].NewLine
				}
				if old > 0 {
					t.Diffs[diffs].OldLine, t.Diffs[diffs].NewLine = old, new
				}
			}
			diffs++
		}
	}
	if len(parts) > 0 {
		c.text = strings.Join(parts, "\n")
		if u.Status == "failed" {
			c.why = c.text
		}
	}

	status := t.Status
	switch {
	case status != session.ItemFailed:
	case c.notRun == "rejected":
		status = session.ItemDeclined // the person said no
	case c.notRun == "cancelled":
		status = session.ItemInterrupted
	}
	t.Status = status
	key := itemKey(id)
	send := func(kind, status string, body object) {
		raw, _ := json.Marshal(body)
		s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, ParentKey: parent, Type: kind, Status: status, Body: raw}})
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := c.input[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	failed := status == session.ItemFailed

	switch c.name {
	case "todo_write", "search_tool":
		// The to-do list arrives as an ACP plan update as well, and that is what is shown. A
		// search of the tool catalogue is Grok finding its own tools, not work for the person.
		c.hidden = true

	case "spawn_subagent":
		f.spawn(s, id, parent, c, status, str("description"), str("prompt"), update != nil)

	case "run_terminal_command":
		body, status := c.command(status)
		body["command"], body["description"] = cmp.Or(str("command"), body["command"].(string)), str("description")
		// One that outran its wait was moved to the background without being asked to.
		body["background"] = c.input["is_background"] == true || f.tasks[id] != nil
		send("command", status, body)

	case "search_replace", "write", "Delete":
		if c.name == "Delete" {
			t.Kind = "delete"
		}
		reason := ""
		if failed {
			reason = clip(c.why)
		}
		body := t.Changes(reason)
		if len(t.Diffs) == 0 {
			// Not shown yet, or a delete, which shows none: the file is still named.
			kind := map[string]string{"write": "add", "Delete": "delete"}[c.name]
			body["changes"] = []object{{"path": str("file_path", "path"), "kind": cmp.Or(kind, "update"), "diff": ""}}
		}
		send("file_change", status, body)

	case "web_search", "web_fetch":
		// A fetch has no input: the address is its title.
		send("web_search", status, object{"query": cmp.Or(str("query", "url"), t.Title), "results": []any{}})

	case "use_tool":
		// An MCP call, wrapped: tool_name is "<server>__<tool>".
		server, name, _ := strings.Cut(str("tool_name"), "__")
		if name == "" {
			server, name = "", server
		}
		var out struct {
			ToolName   string `json:"tool_name"`
			ServerName string `json:"server_name"`
			Output     struct {
				Okay  *string `json:"OkayOutput"`
				Error *string
			}
			IsError bool `json:"is_error"`
		}
		text := c.text
		if json.Unmarshal(c.out, &out) == nil && c.out != nil {
			server, name = cmp.Or(out.ServerName, server), cmp.Or(out.ToolName, name)
			switch {
			case out.Output.Error != nil:
				text = *out.Output.Error
			case out.Output.Okay != nil:
				text = *out.Output.Okay
			}
		}
		var from any
		if server != "" {
			from = server
		}
		send("tool", status, object{"name": cmp.Or(name, "MCP tool"), "server": from, "input": bounded(c.input["tool_input"]), "output": clip(text), "isError": failed || out.IsError})

	default:
		send("tool", status, object{"name": cmp.Or(c.label, c.name, t.Title, "Grok tool"), "server": nil, "input": bounded(c.input), "output": clip(cmp.Or(c.text, readable(c.out))), "isError": failed})
	}
}

// command is a run_terminal_command call's body and status. A call still running reports an
// exit code of 0 that means nothing, so the code is read only once the call is over; and a
// command that exited non-zero is reported by Grok as completed, but it failed.
func (c *call) command(status string) (object, string) {
	var out struct {
		Output    []int
		ForPrompt string `json:"output_for_prompt"`
		ExitCode  *int   `json:"exit_code"`
		Command   string
		Truncated bool
		Dir       string `json:"current_dir"`
	}
	_ = json.Unmarshal(c.out, &out)
	// What the command printed comes as an array of bytes. A snapshot can end part-way
	// through a character; the next one completes it.
	raw := make([]byte, len(out.Output))
	for i, b := range out.Output {
		raw[i] = byte(b)
	}
	text := strings.ToValidUTF8(string(raw), "")
	if len(raw) == 0 {
		text = out.ForPrompt
	}
	if c.out == nil && status == session.ItemFailed {
		text = c.why // it never ran: its input did not validate, say
	}
	var exit *int
	if c.ended && (status == session.ItemCompleted || status == session.ItemFailed) {
		exit = out.ExitCode
		if exit != nil && *exit != 0 {
			status = session.ItemFailed
		}
	}
	output, cut := tail(text)
	body := object{"command": out.Command, "output": output, "outputTruncated": cut || out.Truncated, "exitCode": exit}
	if out.Dir != "" {
		body["cwd"] = out.Dir
	}
	return body, status
}

// readable is the text in a tool's rawOutput, for a call that showed no content of its own:
// the listing, the matches, the result. Anything else is given as the JSON it came as.
func readable(raw json.RawMessage) string {
	var out struct {
		Content     json.RawMessage
		ContentCaps json.RawMessage `json:"Content"`
		FileMatches []struct {
			Path    string
			Matches []struct {
				LineNumber int `json:"line_number"`
				Content    string
			}
		} `json:"file_matches"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return string(raw)
	}
	var text string
	var inner struct{ Content string }
	switch {
	case json.Unmarshal(out.Content, &text) == nil && text != "":
		return text
	case json.Unmarshal(out.ContentCaps, &inner) == nil && inner.Content != "":
		return inner.Content
	case len(out.FileMatches) > 0:
		var b strings.Builder
		for _, f := range out.FileMatches {
			for _, m := range f.Matches {
				fmt.Fprintf(&b, "%s:%d: %s\n", f.Path, m.LineNumber, m.Content)
			}
		}
		return b.String()
	}
	return string(raw)
}

// Leave room for escaped JSON strings and the other fields of a persisted item.
const textLimit = session.MaxItemBody / 12

// tail keeps the end of s, which is where a command's result is.
func tail(s string) (string, bool) {
	if len(s) <= textLimit {
		return s, false
	}
	n := len(s) - textLimit
	for !utf8.RuneStart(s[n]) {
		n++
	}
	return "…" + s[n:], true
}

func clip(s string) string {
	s, _ = tail(s)
	return s
}

// bounded is a tool's input, or a note of its size when it is too big to keep.
func bounded(input any) any {
	if raw, _ := json.Marshal(input); len(raw) > textLimit {
		return object{"omitted": true, "bytes": len(raw)}
	}
	return input
}
