package pi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// record takes one of Pi's session events or extension UI requests. The runtime is locked.
func (rt *runtime) record(kind string, raw json.RawMessage) {
	switch kind {
	case "agent_start":
		// A run nobody prompted for (an extension's, say) is a turn of Pi's own.
		rt.running = true
		if !rt.active {
			rt.begin()
		}
	case "agent_settled":
		var e struct{ Aborted bool }
		_ = json.Unmarshal(raw, &e)
		rt.settled(e.Aborted)
	case "message_start":
		var e struct{ Message struct{ Role string } }
		_ = json.Unmarshal(raw, &e)
		if e.Message.Role == "assistant" {
			rt.finishText()
			rt.blocks = map[int]*text{}
		}
	case "message_update":
		rt.update(raw)
	case "message_end":
		rt.message(raw)
	case "tool_execution_start", "tool_execution_update", "tool_execution_end":
		rt.toolEvent(kind, raw)
	case "queue_update":
		var e struct{ Steering []string }
		_ = json.Unmarshal(raw, &e)
		// The queue is listed whole. Pi takes steers in the order they came, so those no longer
		// in it, from the front, have been read. A clear_queue's empty list is not a reading.
		if !rt.clearing && len(e.Steering) < len(rt.steers) {
			rt.steers = rt.steers[len(rt.steers)-len(e.Steering):]
		}
	case "thinking_level_changed":
		var e struct{ Level string }
		if json.Unmarshal(raw, &e) == nil && e.Level != "" {
			rt.effort = e.Level
		}
	case "session_info_changed":
		var e struct{ Name string }
		if json.Unmarshal(raw, &e) == nil && e.Name != "" {
			rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, Title: &e.Name})
		}
	case "compaction_start", "compaction_end":
		rt.compaction(kind, raw)
	case "auto_retry_start", "auto_retry_end":
		rt.retry(kind, raw)
	case "extension_ui_request":
		rt.ui(raw)
	case "extension_error":
		var e struct{ Event, Error string }
		_ = json.Unmarshal(raw, &e)
		rt.notice("A Pi extension failed in "+e.Event+": "+e.Error, "warning")
	case "agent_end", "turn_start", "turn_end", "entry_appended", "bash_execution_update",
		"summarization_retry_scheduled", "summarization_retry_attempt_start", "summarization_retry_finished":
	default:
		rt.unknown("record "+kind, raw)
	}
}

// update is a message_update: a piece of the assistant message being written.
func (rt *runtime) update(raw json.RawMessage) {
	var e struct {
		Event struct {
			Type    string `json:"type"`
			Index   int    `json:"contentIndex"`
			Delta   string `json:"delta"`
			Content *string
		} `json:"assistantMessageEvent"`
	}
	if json.Unmarshal(raw, &e) != nil || !rt.active {
		return
	}
	ev := e.Event
	switch ev.Type {
	case "text_start", "thinking_start":
		rt.block(ev.Index, ev.Type)
	case "text_delta", "thinking_delta":
		rt.block(ev.Index, ev.Type).append(rt, ev.Delta)
	case "text_end", "thinking_end":
		rt.block(ev.Index, ev.Type).finish(rt, ev.Content)
	case "toolcall_start", "toolcall_delta", "toolcall_end", "start", "done", "error":
		// A call is shown once Pi runs it; the rest is said again by message_end.
	default:
		rt.unknown("assistant event "+ev.Type, raw)
	}
}

// block is the content block at index of the message being written.
func (rt *runtime) block(index int, kind string) *text {
	if rt.blocks == nil {
		rt.blocks = map[int]*text{}
	}
	b := rt.blocks[index]
	if b == nil {
		// Some providers close their reasoning only at the end of the message. A block is not
		// written to once a later one has begun, so it is shown complete before it.
		for i, earlier := range rt.blocks {
			if i < index {
				earlier.finish(rt, nil)
			}
		}
		b = &text{kind: "assistant_message"}
		if strings.HasPrefix(kind, "thinking") {
			b.kind = "reasoning"
		}
		rt.blocks[index] = b
	}
	return b
}

// message is a message_end. An assistant message's content is the last word on its text,
// and its usage counts towards the turn's.
func (rt *runtime) message(raw json.RawMessage) {
	var e struct {
		Message struct {
			Role    string
			Content json.RawMessage
			Usage   *struct {
				Input, Output, CacheRead, CacheWrite, Reasoning int64
			}
			StopReason   string
			ErrorMessage string
		}
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	m := e.Message
	switch m.Role {
	case "assistant":
	case "user", "system", "toolResult", "custom", "bashExecution", "branchSummary", "compactionSummary":
		return
	default:
		rt.unknown("message "+m.Role, raw)
		return
	}
	if !rt.active {
		return
	}
	var blocks []struct {
		Type, Text, Thinking string
	}
	_ = json.Unmarshal(m.Content, &blocks)
	for i, b := range blocks {
		switch b.Type {
		case "text":
			rt.block(i, "text").finish(rt, &b.Text)
		case "thinking":
			rt.block(i, "thinking").finish(rt, &b.Thinking)
		}
	}
	rt.finishText()
	if u := m.Usage; u != nil {
		rt.counted = true
		rt.usage.Input += u.Input
		rt.usage.Output += u.Output
		rt.usage.CacheRead += u.CacheRead
		rt.usage.CacheWrite += u.CacheWrite
		rt.usage.Reasoning += u.Reasoning
	}
	rt.stop, rt.problem = m.StopReason, m.ErrorMessage
}

// text is one block of assistant text or reasoning as it is written. Long text is split into
// items that can each be kept.
type text struct {
	kind string
	keys []string
	full string
	kept int // items completed
	done bool
}

func (t *text) append(rt *runtime, delta string) {
	if t.done || delta == "" {
		return
	}
	t.full += delta
	t.emit(rt, false)
}

// finish completes the block, with content in place of what was streamed when Pi gives it.
func (t *text) finish(rt *runtime, content *string) {
	switch {
	case content != nil && *content != t.full:
		t.full, t.kept = *content, 0
	case t.done:
		return
	}
	t.done = true
	t.emit(rt, true)
}

func (t *text) emit(rt *runtime, final bool) {
	chunks := split(t.full)
	for i := t.kept; i < max(len(chunks), len(t.keys)); i++ {
		if i >= len(t.keys) {
			t.keys = append(t.keys, wire.NewUUID())
		}
		chunk := ""
		if i < len(chunks) {
			chunk = chunks[i]
		}
		closed := final || i < len(chunks)-1
		status := session.ItemRunning
		if closed {
			status = session.ItemCompleted
		}
		rt.item(t.keys[i], t.kind, status, acp.Object{"text": chunk, "streaming": !closed})
		if closed && i == t.kept {
			t.kept++
		}
	}
}

// split is s in pieces that each fit an item, cut on UTF-8 boundaries.
func split(s string) []string {
	var out []string
	for len(s) > acp.TextLimit {
		n := acp.TextLimit
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		out = append(out, s[:n])
		s = s[n:]
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// finishText completes the text blocks of the message being written.
func (rt *runtime) finishText() {
	for i := 0; len(rt.blocks) > 0 && i <= maxIndex(rt.blocks); i++ {
		if b := rt.blocks[i]; b != nil {
			b.finish(rt, nil)
		}
	}
}

func maxIndex(m map[int]*text) int {
	n := 0
	for i := range m {
		n = max(n, i)
	}
	return n
}

func (rt *runtime) item(key, kind, status string, body acp.Object) {
	raw, _ := json.Marshal(body)
	rt.out.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: kind, Status: status, Body: raw}})
}

// notice shows something Pi said about the turn. Said while a prompt is being taken, it waits
// for the turn the prompt opens.
func (rt *runtime) notice(message, level string) {
	if message == "" {
		return
	}
	raw, _ := json.Marshal(acp.Object{"text": message, "level": level})
	e := session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "notice:" + wire.NewUUID(), Type: "notice", Status: session.ItemCompleted, Body: raw}}
	switch {
	case rt.active:
		rt.finishText()
		rt.out.Send(e)
	case rt.prompting:
		rt.held = append(rt.held, e)
	}
}

// compaction shows Pi making its context smaller, and how much smaller.
func (rt *runtime) compaction(kind string, raw json.RawMessage) {
	if !rt.active {
		return
	}
	var e struct {
		Result *struct {
			Before int64 `json:"tokensBefore"`
			After  int64 `json:"estimatedTokensAfter"`
		}
		Aborted      bool
		ErrorMessage string
	}
	_ = json.Unmarshal(raw, &e)
	if rt.compacting == "" {
		rt.compacting = "compact:" + wire.NewUUID()
	}
	rt.finishText()
	if kind == "compaction_start" {
		rt.item(rt.compacting, "compaction", session.ItemRunning, acp.Object{})
		return
	}
	body, status := acp.Object{}, session.ItemCompleted
	switch {
	case e.Result != nil:
		if e.Result.Before > 0 && e.Result.After > 0 {
			body["before"], body["after"] = e.Result.Before, e.Result.After
		}
	case e.Aborted:
		status = session.ItemInterrupted
	default:
		status = session.ItemFailed
	}
	rt.item(rt.compacting, "compaction", status, body)
	rt.compacting = ""
}

// retry shows Pi trying its model again after an error, as one notice kept up to date.
func (rt *runtime) retry(kind string, raw json.RawMessage) {
	if !rt.active {
		return
	}
	var e struct {
		Attempt, MaxAttempts int
		Success              bool
		FinalError           string
	}
	_ = json.Unmarshal(raw, &e)
	if rt.retrying == "" {
		rt.retrying = "notice:" + wire.NewUUID()
	}
	rt.attempts = max(rt.attempts, e.Attempt)
	rt.finishText()
	switch {
	case kind == "auto_retry_start":
		msg := fmt.Sprintf("Pi could not reach its model and is trying again (attempt %d).", e.Attempt)
		if e.MaxAttempts > 0 {
			msg = fmt.Sprintf("Pi could not reach its model and is trying again (attempt %d of %d).", e.Attempt, e.MaxAttempts)
		}
		rt.item(rt.retrying, "notice", session.ItemRunning, acp.Object{"text": msg, "level": "warning"})
		return
	case e.Success:
		rt.item(rt.retrying, "notice", session.ItemCompleted, acp.Object{"text": fmt.Sprintf("Pi reached its model again after %d more tries.", rt.attempts), "level": "info"})
	default:
		rt.item(rt.retrying, "notice", session.ItemFailed, acp.Object{"text": fmt.Sprintf("Pi could not reach its model in %d more tries.", rt.attempts), "level": "warning"})
		if e.FinalError != "" {
			rt.problem = e.FinalError
		}
	}
	rt.retrying, rt.attempts = "", 0
}

// closeNotices settles a compaction or retry still showing as running when the turn ends.
func (rt *runtime) closeNotices(turn string) {
	status := session.ItemInterrupted
	if turn == session.TurnFailed {
		status = session.ItemFailed
	}
	if rt.compacting != "" {
		rt.item(rt.compacting, "compaction", status, acp.Object{})
		rt.compacting = ""
	}
	if rt.retrying != "" {
		rt.item(rt.retrying, "notice", status, acp.Object{"text": "Pi stopped trying to reach its model.", "level": "warning"})
		rt.retrying, rt.attempts = "", 0
	}
}

// tool is one tool call of the turn, as far as Pi has said.
type tool struct {
	name    string
	input   json.RawMessage
	status  string
	output  string
	cut     bool
	exit    *int
	isError bool
	// outcome is ItemDeclined or ItemBlocked when the host refused the call, with why.
	outcome, reason string
	server, mcp     string     // an MCP tool's server and its own name for the tool
	changes         acp.Object // a file change's body, from its input
}

func (rt *runtime) toolEvent(kind string, raw json.RawMessage) {
	var e struct {
		ID      string          `json:"toolCallId"`
		Name    string          `json:"toolName"`
		Args    json.RawMessage `json:"args"`
		Partial *result         `json:"partialResult"`
		Result  *result         `json:"result"`
		IsError bool            `json:"isError"`
	}
	if json.Unmarshal(raw, &e) != nil || e.ID == "" || !rt.active {
		return
	}
	t := rt.tools[e.ID]
	if t == nil {
		rt.finishText()
		t = &tool{name: e.Name, input: e.Args, status: session.ItemRunning}
		rt.tools[e.ID] = t
		rt.order = append(rt.order, e.ID)
		rt.describe(t)
	}
	switch kind {
	case "tool_execution_update":
		if e.Partial != nil {
			t.output, t.cut = e.Partial.text(), false
		}
	case "tool_execution_end":
		t.isError = e.IsError
		if r := e.Result; r != nil {
			t.output, t.cut = r.text(), false
			var structured struct {
				Output    *string
				Truncated bool
				ExitCode  *int `json:"exit_code"`
			}
			if json.Unmarshal(r.Structured, &structured) == nil {
				if structured.Output != nil {
					t.output = *structured.Output
				}
				t.cut, t.exit = structured.Truncated, structured.ExitCode
			}
			var details struct {
				Server, Tool, Patch string
			}
			_ = json.Unmarshal(r.Details, &details)
			if details.Server != "" && details.Tool != "" {
				t.server, t.mcp = details.Server, details.Tool
			}
			if details.Patch != "" && t.changes != nil && !e.IsError {
				t.changes = changeBody(t.path(rt), "update", unifiedPatch(details.Patch))
			}
		}
		switch {
		case t.outcome != "":
			t.status = t.outcome
		case e.IsError && rt.interrupted:
			t.status = session.ItemInterrupted
		case e.IsError || t.exit != nil && *t.exit != 0:
			t.status = session.ItemFailed
		default:
			t.status = session.ItemCompleted
		}
	}
	rt.report(e.ID, t)
}

// result is what a tool returned, or has so far.
type result struct {
	Content    []struct{ Type, Text string }
	Details    json.RawMessage
	Structured json.RawMessage `json:"structuredContent"`
}

func (r *result) text() string {
	var parts []string
	for _, c := range r.Content {
		if c.Type == "text" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// describe works out what a call is from its name and input, before it runs.
func (rt *runtime) describe(t *tool) {
	if server, name, ok := mcpName(t.name); ok {
		t.server, t.mcp = server, name
		if own := rt.names[server]; own != "" {
			t.server = own
		}
		return
	}
	var in struct{ Content string }
	_ = json.Unmarshal(t.input, &in)
	switch t.name {
	case "edit":
		var edits struct {
			Edits []struct{ OldText, NewText string } `json:"edits"`
		}
		_ = json.Unmarshal(t.input, &edits)
		path := t.path(rt)
		// One call, so that the replacements share what an item may hold.
		all := &acp.Tool{Kind: "edit"}
		for _, e := range edits.Edits {
			old := e.OldText
			all.Diffs = append(all.Diffs, acp.Diff{Path: path, Old: &old, New: e.NewText})
		}
		var diffs []string
		list, _ := all.Changes("")["changes"].([]acp.Object)
		for _, c := range list {
			if d, ok := c["diff"].(string); ok {
				diffs = append(diffs, d)
			}
		}
		t.changes = changeBody(path, "update", strings.Join(diffs, ""))
	case "write":
		path := t.path(rt)
		d := acp.Diff{Path: path, New: in.Content}
		// The file as it is before the call runs: Pi asks the host before it writes.
		if old, ok := readSmall(path); ok {
			d.Old = &old
		}
		t.changes = (&acp.Tool{Kind: "edit", Diffs: []acp.Diff{d}}).Changes("")
	}
}

// path is a file tool's target as Pi resolves it: against the session's folder, with a
// leading @ dropped and ~ for the home folder.
func (t *tool) path(rt *runtime) string {
	p, _ := target(t.input)
	return resolve(rt.cwd, rt.home(), p)
}

func changeBody(path, kind, diff string) acp.Object {
	return acp.Object{"changes": []acp.Object{{"path": path, "kind": kind, "diff": diff}}}
}

// readSmall is a regular file's text, when it is small enough to show a change to.
func readSmall(path string) (string, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return "", false
	}
	b, err := os.ReadFile(path)
	return string(b), err == nil
}

// unifiedPatch is Pi's patch without its file header lines, cut to what an item holds.
func unifiedPatch(patch string) string {
	lines := strings.SplitAfter(patch, "\n")
	for len(lines) > 0 && (strings.HasPrefix(lines[0], "--- ") || strings.HasPrefix(lines[0], "+++ ")) {
		lines = lines[1:]
	}
	out := strings.Join(lines, "")
	if len(out) <= session.MaxItemBody/2 {
		return out
	}
	if i := strings.LastIndexByte(out[:session.MaxItemBody/2], '\n'); i >= 0 {
		return out[:i+1]
	}
	return ""
}

// mcpName splits mcp__<server>__<tool>.
func mcpName(name string) (server, tool string, ok bool) {
	parts := strings.SplitN(name, "__", 3)
	if len(parts) != 3 || parts[0] != "mcp" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// report sends a tool call's item as it now stands, in the shapes the ACP harnesses use.
func (rt *runtime) report(id string, t *tool) {
	out, cut := acp.Tail(t.output)
	cut = cut || t.cut
	if t.outcome != "" && t.status == t.outcome {
		out, cut = t.reason, false
	}
	switch {
	case t.name == "bash" || t.name == "powershell":
		var in struct{ Command string }
		_ = json.Unmarshal(t.input, &in)
		rt.item(id, "command", t.status, acp.Object{"command": in.Command, "description": "", "output": out, "outputTruncated": cut, "exitCode": t.exit, "background": false})
	case t.changes != nil:
		body := acp.Object{"changes": t.changes["changes"]}
		if t.status != session.ItemRunning && t.status != session.ItemCompleted {
			body["error"] = out
		}
		rt.item(id, "file_change", t.status, body)
	case t.mcp != "":
		rt.item(id, "tool", t.status, acp.Object{"name": "mcp__" + t.server + "__" + t.mcp, "server": t.server, "input": acp.BoundedInput(t.input), "output": out, "isError": t.status != session.ItemRunning && t.status != session.ItemCompleted})
	default:
		rt.item(id, "tool", t.status, acp.Object{"name": t.name, "server": nil, "input": acp.BoundedInput(t.input), "output": out, "isError": t.status != session.ItemRunning && t.status != session.ItemCompleted})
	}
}

// closeTools settles the calls Pi never finished reporting: cut off with an interrupted turn,
// or failed for want of a result in one that went on.
func (rt *runtime) closeTools(turn string) {
	status := session.ItemInterrupted
	if turn == session.TurnCompleted {
		status = session.ItemFailed
	}
	for _, id := range rt.order {
		if t := rt.tools[id]; t.status == session.ItemRunning {
			t.status = status
			rt.report(id, t)
		}
	}
}

// resolve is p as Pi's file tools resolve it in cwd, for a process whose home is home.
func resolve(cwd, home, p string) string {
	p = strings.TrimPrefix(p, "@")
	if home != "" {
		if p == "~" {
			p = home
		} else if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}
