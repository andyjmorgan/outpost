package claudecode

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpapp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// replay is one of the recorded transcripts (testdata/recorded) run through the translator.
type replay struct {
	events    []session.AdapterEvent
	unknown   map[string]int
	results   int // result lines in the recording
	asked     int // permission requests in the recording
	mismatch  []string
	openTools []string
}

// run feeds a recording to a translator: the CLI's stdout lines in, and at each line the client
// wrote, the same step the runtime takes. Where the recording answered a permission request,
// the translator's answer must come out the same.
func run(t *testing.T, name string) *replay {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "recorded", name+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &replay{unknown: map[string]int{}}
	tr := NewTranslator()
	tr.OnUnknown = func(where string, _ json.RawMessage) { r.unknown[where]++ }
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var rec struct {
			Type  string          `json:"type"`
			Frame json.RawMessage `json:"frame"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil || len(rec.Frame) == 0 {
			continue
		}
		var frame struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
			Response struct {
				RequestID string         `json:"request_id"`
				Response  map[string]any `json:"response"`
			} `json:"response"`
		}
		_ = json.Unmarshal(rec.Frame, &frame)
		switch {
		case rec.Type == "expect_outbound" && frame.Type == "control_request" && frame.Request.Subtype == "interrupt":
			tr.Interrupting()
			continue
		case rec.Type == "expect_outbound" && frame.Type == "control_response":
			// What the recording answered: ours must come out the same.
			want := frame.Response.Response
			decision := map[any]string{"allow": "accept", "deny": "decline"}[want["behavior"]]
			if want["interrupt"] == true {
				decision = "cancel"
			} else if want["updatedPermissions"] != nil {
				decision = "accept_session"
			}
			reply, ok := tr.Answer(frame.Response.RequestID, session.Answer{Decision: decision})
			if !ok {
				r.mismatch = append(r.mismatch, "no open request "+frame.Response.RequestID)
				continue
			}
			b, _ := json.Marshal(reply["response"].(map[string]any)["response"])
			var got map[string]any
			_ = json.Unmarshal(b, &got)
			if !reflect.DeepEqual(got, want) {
				r.mismatch = append(r.mismatch, fmt.Sprintf("answered %s for a recorded %s", b, mustJSON(want)))
			}
			continue
		case rec.Type != "emit_inbound":
			continue
		case frame.Type == "control_request" && frame.Request.Subtype == "can_use_tool":
			r.asked++
		case frame.Type == "result":
			r.results++
		}
		r.events = append(r.events, tr.Line(rec.Frame).Events...)
	}
	r.openTools = tr.OpenTools()
	return r
}

func (r *replay) kinds(kind string) []session.AdapterEvent {
	var out []session.AdapterEvent
	for _, e := range r.events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// items returns the last state of each item, in the order they first appeared.
func (r *replay) items() []*session.ItemUpdate {
	var order []string
	last := map[string]*session.ItemUpdate{}
	for _, e := range r.kinds(session.EventItem) {
		if _, ok := last[e.Item.Key]; !ok {
			order = append(order, e.Item.Key)
		}
		last[e.Item.Key] = e.Item
	}
	out := make([]*session.ItemUpdate, 0, len(order))
	for _, k := range order {
		out = append(out, last[k])
	}
	return out
}

func (r *replay) ofType(typ string) []*session.ItemUpdate {
	var out []*session.ItemUpdate
	for _, it := range r.items() {
		if it.Type == typ {
			out = append(out, it)
		}
	}
	return out
}

func field(it *session.ItemUpdate, name string) any {
	var m map[string]any
	_ = json.Unmarshal(it.Body, &m)
	return m[name]
}

// Every recording goes through with nothing unrecognised, every turn ending, every permission
// request surfacing, and every answer matching what the recorded client sent.
func TestEveryRecordingTranslates(t *testing.T) {
	files, _ := filepath.Glob("testdata/recorded/*.ndjson")
	if len(files) < 15 {
		t.Fatalf("only %d recordings found", len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".ndjson")
		t.Run(name, func(t *testing.T) {
			r := run(t, name)
			if len(r.unknown) > 0 {
				keys := make([]string, 0, len(r.unknown))
				for k, n := range r.unknown {
					keys = append(keys, k+" x"+string(rune('0'+min(n, 9))))
				}
				sort.Strings(keys)
				t.Errorf("shapes the translator does not know: %v", keys)
			}
			if got := len(r.kinds(session.EventTurnEnded)); got != r.results {
				t.Errorf("%d turns ended for %d results", got, r.results)
			}
			if got := len(r.kinds(session.EventRequestOpened)); got != r.asked {
				t.Errorf("%d requests opened for %d asked", got, r.asked)
			}
			for _, m := range r.mismatch {
				t.Errorf("answer: %s", m)
			}
			for _, it := range r.items() {
				if it.Key == "" || it.Type == "" || len(it.Body) == 0 {
					t.Errorf("a malformed item: %+v", it)
				}
			}
			for _, e := range r.kinds(session.EventRequestOpened) {
				if len(e.Request.Options) < 2 {
					t.Errorf("request %q cannot be declined: %+v", e.Request.Title, e.Request.Options)
				}
			}
		})
	}
}

func TestWhatTheRecordingsBecome(t *testing.T) {
	// A plain answer.
	r := run(t, "simple")
	msgs := r.ofType("assistant_message")
	if len(msgs) == 0 || field(msgs[len(msgs)-1], "text") == "" || field(msgs[len(msgs)-1], "streaming") != false || msgs[len(msgs)-1].Status != session.ItemCompleted {
		t.Fatalf("simple: %d assistant messages, last %s", len(msgs), msgs[len(msgs)-1].Body)
	}
	if meta := r.kinds(session.EventMeta); len(meta) == 0 || meta[0].NativeSessionID == nil || meta[0].Model == nil {
		t.Fatal("simple: the session id and model were not reported")
	}
	if r.events[0].Kind != session.EventMeta && r.events[0].Kind != session.EventTurnStarted {
		t.Fatalf("simple: first event is %s", r.events[0].Kind)
	}

	// A command that needed approval.
	r = run(t, "tool_call_read_only_on_request")
	cmds := r.ofType("command")
	if len(cmds) != 1 || cmds[0].Status != session.ItemCompleted || !strings.Contains(field(cmds[0], "command").(string), "printf") {
		t.Fatalf("approval: commands %+v", cmds)
	}
	req := r.kinds(session.EventRequestOpened)[0].Request
	var detail map[string]any
	_ = json.Unmarshal(req.Detail, &detail)
	decisions := []string{}
	for _, o := range req.Options {
		decisions = append(decisions, o.Decision)
	}
	if req.Kind != "command" || detail["command"] == "" || detail["blockedPath"] == "" || strings.Join(decisions, ",") != "accept,accept_session,decline,cancel" {
		t.Fatalf("approval: request %s %v %v", req.Kind, detail, decisions)
	}

	// A denied write stays denied.
	r = run(t, "tool_call_denied_write")
	if len(r.kinds(session.EventRequestOpened)) == 0 && len(r.ofType("file_change"))+len(r.ofType("command")) == 0 {
		t.Fatal("denied write: nothing to deny was seen")
	}

	// A sub-agent's work hangs under its card.
	r = run(t, "subagent")
	subs := r.ofType("subagent")
	if len(subs) == 0 || subs[0].Status != session.ItemCompleted || field(subs[0], "result") == "" || field(subs[0], "model") != "claude-haiku-5-5" {
		t.Fatalf("subagent: %+v", subs)
	}
	children := 0
	for _, it := range r.items() {
		if it.ParentKey == subs[0].Key {
			children++
		}
	}
	if children == 0 {
		t.Fatal("subagent: none of its work is nested under it")
	}

	// Sub-agents sent to the background: the call hands back only "launched", so what each found
	// comes from its notification.
	bg := run(t, "subagent_background").ofType("subagent")
	if len(bg) != 2 {
		t.Fatalf("background subagents: %d cards", len(bg))
	}
	for _, s := range bg {
		if s.Status != session.ItemCompleted || field(s, "result") == "" || field(s, "background") != false {
			t.Fatalf("background subagent: %s %s", s.Status, s.Body)
		}
	}

	// A web search.
	if r = run(t, "web_search"); len(r.ofType("web_search")) == 0 && len(r.ofType("tool")) == 0 {
		t.Fatal("web search: no search item")
	}

	// A background task shows as running, then gone.
	r = run(t, "claude_background_task_wake")
	tasks := r.kinds(session.EventTasks)
	if len(tasks) < 2 || len(tasks[0].Tasks) == 0 || len(tasks[len(tasks)-1].Tasks) != 0 {
		t.Fatalf("background task: %d task updates", len(tasks))
	}
	if ends := r.kinds(session.EventTurnEnded); len(ends) < 2 {
		t.Fatalf("background task: the wake-up turn is missing (%d turns)", len(ends))
	}
	// task_updated says it completed and when, then the notification gives its exit code: only
	// the notification carries the code. (Older CLIs emptied the list first; 2.1.335 empties it
	// last. Either way an end is the CLI's word, not the list's.)
	ends := []session.TaskEnd{}
	for _, e := range r.events {
		if e.Kind == session.EventTaskEnded {
			ends = append(ends, *e.TaskEnd)
		}
	}
	if len(ends) != 2 || ends[0].Status != session.TaskCompleted || ends[0].EndedAt == nil || ends[0].ExitCode != nil ||
		ends[1].ExitCode == nil || *ends[1].ExitCode != 0 || ends[1].Key == "" || ends[0].ID != ends[1].ID {
		t.Fatalf("background task ends: %+v", ends)
	}

	// The three ways a turn goes wrong.
	failed := func(name, class string) bool {
		for _, e := range run(t, name).kinds(session.EventTurnEnded) {
			if e.Status == session.TurnFailed && e.Failure != nil && e.Failure.Class == class && e.Failure.Message != "" {
				return true
			}
		}
		return false
	}
	if !failed("claude_result_is_error", "permission") {
		t.Fatal("failed sign-in: no turn failed as a permission error")
	}
	if !failed("claude_not_logged_in", "permission") {
		t.Fatal("no sign-in at all: no turn failed as a permission error")
	}
	// A 429 "All credentials for model … are cooling down" is the provider short of capacity
	// for a moment, not a quota with a reset. (Not something a recording can be made of on
	// demand, so the line is written out here.)
	cooling := NewTranslator()
	cooling.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"API Error: 429 All credentials for model claude-haiku-5-5 are cooling down"}]}}`))
	res := cooling.Line([]byte(`{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error: 429 All credentials for model claude-haiku-5-5 are cooling down"}`))
	if e := res.Events[len(res.Events)-1]; e.Kind != session.EventTurnEnded || e.Status != session.TurnFailed || e.Failure == nil || e.Failure.Class != "provider" {
		t.Fatalf("credentials cooling down: %+v", e)
	}
	// An interrupt mid-tool. The CLI ends the turn with an error result, which after an
	// interrupt is an interrupt and not a failure, and nothing is left running. (Should a CLI
	// stop without a result line, the runtime ends the turn itself.)
	if r := run(t, "turn_interrupt_mid_tool"); len(r.openTools) != 0 || len(r.kinds(session.EventTurnEnded)) != 1 ||
		r.kinds(session.EventTurnEnded)[0].Status != session.TurnInterrupted {
		t.Fatalf("interrupt mid-tool: %+v, open tools %v", r.kinds(session.EventTurnEnded), r.openTools)
	}
	tr := NewTranslator()
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"working"}]}}`))
	if !tr.InTurn() {
		t.Fatal("not in a turn after output")
	}
	tr.Interrupting()
	res = tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if e := res.Events[len(res.Events)-1]; e.Status != session.TurnInterrupted || e.Failure != nil || tr.InTurn() {
		t.Fatalf("a result after an interrupt: %s %+v", e.Status, e.Failure)
	}
	// The same result with no interrupt asked for is a failure.
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"working"}]}}`))
	res = tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if e := res.Events[len(res.Events)-1]; e.Status != session.TurnFailed {
		t.Fatalf("an unasked-for error result: %s", e.Status)
	}
}

func TestAnswers(t *testing.T) {
	ask := func(tool string, input, suggestions string) (*Translator, session.AdapterEvent) {
		tr := NewTranslator()
		line, _ := json.Marshal(map[string]any{"type": "control_request", "request_id": "r1", "request": map[string]any{
			"subtype": "can_use_tool", "tool_name": tool, "input": json.RawMessage(input), "permission_suggestions": json.RawMessage(suggestions)}})
		res := tr.Line(line)
		return tr, res.Events[len(res.Events)-1]
	}
	inner := func(reply map[string]any) map[string]any {
		return reply["response"].(map[string]any)["response"].(map[string]any)
	}

	// Allow for the session passes the CLI's own suggested rules back.
	tr, _ := ask("Bash", `{"command":"ls"}`, `[{"type":"addRules","rules":[{"toolName":"Bash"}],"destination":"session"}]`)
	reply, _ := tr.Answer("r1", session.Answer{Decision: "accept_session"})
	if got := inner(reply); got["behavior"] != "allow" || got["updatedPermissions"] == nil {
		t.Fatalf("allow for session: %v", got)
	}
	if _, again := tr.Answer("r1", session.Answer{Decision: "accept"}); again {
		t.Fatal("a request was answered twice")
	}

	// Deny with a reason, and deny-and-stop.
	tr, _ = ask("Bash", `{"command":"rm -rf /"}`, `null`)
	reply, _ = tr.Answer("r1", session.Answer{Decision: "decline", Feedback: "use trash"})
	if got := inner(reply); got["behavior"] != "deny" || !strings.Contains(got["message"].(string), "use trash") || got["interrupt"] != nil {
		t.Fatalf("decline: %v", got)
	}
	tr, _ = ask("Bash", `{"command":"x"}`, `null`)
	reply, _ = tr.Answer("r1", session.Answer{Decision: "cancel"})
	if got := inner(reply); got["behavior"] != "deny" || got["interrupt"] != true {
		t.Fatalf("cancel: %v", got)
	}

	// Nothing at all is never an approval.
	tr, _ = ask("Bash", `{"command":"x"}`, `null`)
	reply, _ = tr.Answer("r1", session.Answer{})
	if got := inner(reply); got["behavior"] != "deny" {
		t.Fatalf("an empty answer allowed a tool call: %v", got)
	}

	// A question: answers go back keyed by the question's text.
	tr, opened := ask("AskUserQuestion", `{"questions":[{"question":"Which database?","header":"DB","multiSelect":true,"options":[{"label":"Postgres"},{"label":"SQLite"}]}]}`, `null`)
	q := opened.Request
	if q.Kind != "question" || len(q.Questions) != 1 || !q.Questions[0].Multi || len(q.Questions[0].Options) != 2 {
		t.Fatalf("question: %+v", q)
	}
	reply, _ = tr.Answer("r1", session.Answer{Answers: map[string][]string{"q0": {"Postgres", "SQLite"}}})
	got := inner(reply)
	answers := got["updatedInput"].(map[string]any)["answers"].(map[string]string)
	if got["behavior"] != "allow" || answers["Which database?"] != "Postgres, SQLite" {
		t.Fatalf("question answer: %v", got)
	}

	// A plan to approve.
	_, opened = ask("ExitPlanMode", `{"plan":"1. do it"}`, `null`)
	if opened.Request.Kind != "plan" || !strings.Contains(string(opened.Request.Detail), "do it") {
		t.Fatalf("plan: %+v", opened.Request)
	}

	// A request the CLI withdraws.
	tr, _ = ask("Bash", `{"command":"x"}`, `null`)
	res := tr.Line([]byte(`{"type":"control_cancel_request","request_id":"r1"}`))
	if len(res.Events) != 1 || res.Events[0].Kind != session.EventRequestClosed {
		t.Fatalf("withdrawn request: %+v", res.Events)
	}
	// A control request this client never asked for gets an error, not silence.
	res = tr.Line([]byte(`{"type":"control_request","request_id":"h1","request":{"subtype":"hook_callback"}}`))
	if len(res.Replies) != 1 || !strings.Contains(string(mustJSON(res.Replies[0])), `"subtype":"error"`) {
		t.Fatalf("unsupported control request: %+v", res.Replies)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// The five reported outlines replayed with synthetic values. The timestamps on later CLI
// versions do not change the meaning of either system message.
func TestReportedShapes(t *testing.T) {
	fixture, err := os.ReadFile("testdata/reported_shapes.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTranslator()
	tr.OnUnknown = func(where string, _ json.RawMessage) { t.Fatalf("unexpected report: %s", where) }
	var notices []string
	var elicitation []byte
	for _, line := range strings.Split(strings.TrimSpace(string(fixture)), "\n") {
		res := tr.Line([]byte(line))
		if len(res.Replies) != 0 {
			t.Fatalf("unsolicited reply: %v", res.Replies)
		}
		for _, e := range res.Events {
			switch e.Kind {
			case session.EventItem:
				if e.Item.Type != "notice" || e.Item.Status != session.ItemCompleted {
					t.Fatalf("unexpected item: %+v", e.Item)
				}
				notices = append(notices, e.Item.Key+" "+field(e.Item, "level").(string)+" "+field(e.Item, "text").(string))
			case session.EventRequestOpened:
				r := e.Request
				var d map[string]string
				if r.Key != "e1" || r.Kind != "elicitation" || json.Unmarshal(r.Detail, &d) != nil ||
					d["url"] != "https://example.invalid/connect" || d["message"] != "Connect your calendar." || d["server"] != "calendar" ||
					!reflect.DeepEqual(r.Options, []session.Option{{Decision: "accept", Label: "I’m done, continue"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}) {
					t.Fatalf("elicitation: %+v, detail %s", r, r.Detail)
				}
				elicitation = []byte(line)
			}
		}
	}
	want := []string{"notice:i1 info A task finished.", "notice:n1 warning The model declined this request.",
		"notice:i2 warning A task needs attention.", "notice:n2 warning Claude declined the calendar request."}
	if !reflect.DeepEqual(notices, want) {
		t.Fatalf("notices: %v", notices)
	}
	if elicitation == nil {
		t.Fatal("URL request never opened")
	}
	for _, decision := range []string{"accept", "decline", "cancel"} {
		reply, ok := tr.Answer("e1", session.Answer{Decision: decision})
		if !ok || !reflect.DeepEqual(reply, controlReply("e1", map[string]any{"action": decision}, "")) {
			t.Fatalf("%s reply: %v", decision, reply)
		}
		if _, ok := tr.Answer("e1", session.Answer{Decision: decision}); ok {
			t.Fatal("answered the same request twice")
		}
		tr.Line(elicitation)
	}
	res := tr.Line([]byte(`{"type":"control_cancel_request","request_id":"e1"}`))
	if len(res.Events) != 1 || res.Events[0].Outcome != session.RequestCancelled {
		t.Fatalf("withdrawn elicitation: %+v", res)
	}
	if _, ok := tr.Answer("e1", session.Answer{Decision: "accept"}); ok {
		t.Fatal("answered a withdrawn request")
	}
	tr.Prompted("stopped")
	tr.Abandon("stopped")
	res = tr.Line(elicitation)
	if len(res.Events) != 0 || !reflect.DeepEqual(res.Replies, []any{controlReply("e1", map[string]any{"action": "cancel"}, "")}) {
		t.Fatalf("elicitation on a stopped turn: %+v", res)
	}
}

func TestModesAndLines(t *testing.T) {
	// A mode this build does not know asks first: it is never taken for full access.
	for mode, want := range map[string]string{session.ModeAsk: "default", session.ModeAcceptEdits: "acceptEdits", session.ModeAuto: "auto", session.ModeFullAccess: "bypassPermissions", "": "default",
		"yolo": "default", "Full-Access": "default", "bypassPermissions": "default"} {
		if got := CLIMode(mode, false); got != want {
			t.Errorf("mode %q is %q, want %q", mode, got, want)
		}
	}
	if CLIMode(session.ModeFullAccess, true) != "plan" {
		t.Error("plan does not override the mode")
	}
	l := UserLine("s1", "u1", "hello", nil, "")
	if string(mustJSON(l["message"])) != `{"content":"hello","role":"user"}` || l["uuid"] != "u1" || l["session_id"] != "s1" {
		t.Errorf("user line: %s", mustJSON(l))
	}
	l = UserLine("s1", "u1", "look", []map[string]any{{"type": "image"}}, "next")
	if !strings.Contains(string(mustJSON(l)), `[{"text":"look","type":"text"},{"type":"image"}]`) || l["priority"] != "next" {
		t.Errorf("user line with an image: %s", mustJSON(l))
	}
}

// A sub-agent sent to the background outlives the tool call that started it: its card keeps
// saying it is working until its task ends, however the call itself came back.
func TestABackgroundSubAgentFollowsItsTask(t *testing.T) {
	tr := NewTranslator()
	last := func(res Result) *session.ItemUpdate {
		var it *session.ItemUpdate
		for _, e := range res.Events {
			if e.Kind == session.EventItem && e.Item.Type == "subagent" {
				it = e.Item
			}
		}
		return it
	}
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"description":"Survey the tests","prompt":"List them","subagent_type":"Explore","run_in_background":true}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"t1","tool_use_id":"toolu_bg","task_type":"local_agent","is_backgrounded":true}`))
	launched := last(tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched successfully."}]}}`)))
	if launched == nil || launched.Status != session.ItemRunning {
		t.Fatalf("after the call returned: %+v", launched)
	}
	var b map[string]any
	_ = json.Unmarshal(launched.Body, &b)
	if b["background"] != true || b["result"] != "" {
		t.Fatalf("the card while it works in the background: %v", b)
	}
	streamed := last(tr.Line([]byte(`{"type":"stream_event","parent_tool_use_id":"toolu_bg","event":{"type":"message_start","message":{"id":"m_bg","model":"claude-haiku-4-5"}}}`)))
	if streamed == nil || streamed.Key != launched.Key || field(streamed, "model") != "claude-haiku-4-5" || field(streamed, "background") != true {
		t.Fatalf("the background agent's model: %+v", streamed)
	}
	// The turn that started it can end; nothing about that finishes the sub-agent.
	tr.Line([]byte(`{"type":"result","subtype":"success","is_error":false}`))
	done := last(tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"t1","tool_use_id":"toolu_bg","status":"completed","summary":"done"}`)))
	if done == nil || done.Status != session.ItemCompleted || done.Key != launched.Key || field(done, "model") != "claude-haiku-4-5" {
		t.Fatalf("after its task ended: %+v", done)
	}
	// One that was not in the background finishes with its call, as before.
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"description":"Quick look","prompt":"Look"}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"t2","tool_use_id":"toolu_fg","task_type":"local_agent","is_backgrounded":false}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"t2","tool_use_id":"toolu_fg","status":"completed"}`))
	if fg := last(tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","content":"All good."}]}}`))); fg == nil || fg.Status != session.ItemCompleted {
		t.Fatalf("a sub-agent in the foreground: %+v", fg)
	}
}

// A line the translator has no mapping for is put in the conversation, not dropped.
// system/dev_intent says the CLI has noticed a mobile app being built. Nothing is shown for it.
func TestDevIntentIsQuiet(t *testing.T) {
	tr := NewTranslator()
	tr.OnUnknown = func(where string, _ json.RawMessage) { t.Fatalf("unexpected report: %s", where) }
	res := tr.Line([]byte(`{"type":"system","subtype":"dev_intent","uuid":"d1","session_id":"s1","written_at":"2026-12-06T00:34:00.000Z","kind":"ios_app","trigger":"swift_edit"}`))
	if len(res.Events) != 0 || len(res.Replies) != 0 {
		t.Fatalf("a dev_intent line: %+v", res)
	}

	// The recording with the line in it shows the edit and nothing else.
	raw, err := os.ReadFile("testdata/recorded/claude_dev_intent.ndjson")
	if err != nil || !strings.Contains(string(raw), `"subtype":"dev_intent"`) {
		t.Fatalf("the recording has no dev_intent line: %v", err)
	}
	r := run(t, "claude_dev_intent")
	if len(r.unknown) != 0 {
		t.Fatalf("unknown shapes: %v", r.unknown)
	}
	for _, e := range r.events {
		if e.Item != nil && (e.Item.Type == "unknown" || e.Item.Type == "notice") {
			t.Fatalf("shown: %+v", e.Item)
		}
	}
}

func TestAnUnknownLineIsShown(t *testing.T) {
	tr := NewTranslator()
	res := tr.Line([]byte(`{"type":"system","subtype":"hologram_ready","depth":3}`))
	if len(res.Events) != 1 || res.Events[0].Item == nil || res.Events[0].Item.Type != "unknown" {
		t.Fatalf("an unknown line: %+v", res.Events)
	}
	var b map[string]any
	_ = json.Unmarshal(res.Events[0].Item.Body, &b)
	if b["where"] != "claude system/hologram_ready" || b["count"] != float64(1) {
		t.Fatalf("the card: %v", b)
	}
	// A sub-agent's unknown line goes under its card, counted apart from the main thread's.
	res = tr.Line([]byte(`{"type":"system","subtype":"hologram_ready","parent_tool_use_id":"task1"}`))
	if len(res.Events) != 1 || res.Events[0].Item.ParentKey != "tool:task1" || res.Events[0].Item.Key == "unknown:claude system/hologram_ready" {
		t.Fatalf("a sub-agent's unknown line: %+v", res.Events)
	}
	_ = json.Unmarshal(res.Events[0].Item.Body, &b)
	if b["count"] != float64(1) {
		t.Fatalf("the sub-agent's card: %v", b)
	}
	// A request a sub-agent names only by its agent id, of a kind not handled, goes under it too.
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"description":"Look","prompt":"Look"}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"t9","tool_use_id":"toolu_a","task_type":"local_agent"}`))
	var under string
	for _, e := range tr.Line([]byte(`{"type":"control_request","request_id":"r1","request":{"subtype":"hologram","agent_id":"t9"}}`)).Events {
		if e.Item != nil && e.Item.Type == "unknown" {
			under = e.Item.ParentKey
		}
	}
	if under != "tool:toolu_a" {
		t.Fatalf("a sub-agent's unsupported request went under %q", under)
	}
}

// A command sent to the background keeps saying it runs until its task ends, the way a
// background sub-agent does, and then says how it ended.
func TestABackgroundCommandFollowsItsTask(t *testing.T) {
	tr := NewTranslator()
	last := func(res Result) *session.ItemUpdate {
		var it *session.ItemUpdate
		for _, e := range res.Events {
			if e.Kind == session.EventItem && e.Item.Type == "command" {
				it = e.Item
			}
		}
		return it
	}
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_b","name":"Bash","input":{"command":"make test","run_in_background":true}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"toolu_b","task_type":"local_bash","is_backgrounded":true}`))
	running := last(tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b","content":"Command running in background with ID: b1."}]}}`)))
	if running == nil || running.Status != session.ItemRunning || field(running, "background") != true || field(running, "output") != "Command running in background with ID: b1." {
		t.Fatalf("after the call returned: %+v", running)
	}
	tr.Line([]byte(`{"type":"result","subtype":"success","is_error":false}`))
	done := last(tr.Line([]byte(`{"type":"system","subtype":"task_notification","task_id":"b1","tool_use_id":"toolu_b","status":"completed","summary":"Background command \"make test\" completed (exit code 2)"}`)))
	if done == nil || done.Key != running.Key || done.Status != session.ItemFailed {
		t.Fatalf("after its task ended: %+v", done)
	}
	// One still running when the process ends is settled with it.
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"toolu_m","name":"Monitor","input":{"command":"tail -f log"}}]}}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"b2","tool_use_id":"toolu_m","task_type":"local_bash"}`))
	tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_m","content":"Monitor started"}]}}`))
	if gone := tr.Gone(); len(gone) != 1 || gone[0].Item.Status != session.ItemInterrupted || field(gone[0].Item, "background") != nil {
		t.Fatalf("at exit: %+v", gone)
	}
}

// Lines this code cannot read are shown, not dropped.
func TestUnreadableLinesAreShown(t *testing.T) {
	tr := NewTranslator()
	var seen []string
	tr.OnUnknown = func(where string, _ json.RawMessage) { seen = append(seen, where) }
	for _, line := range []string{`{"kind":"mystery"}`, `not json at all`} {
		if res := tr.Line([]byte(line)); len(res.Events) != 1 || res.Events[0].Item == nil || res.Events[0].Item.Type != "unknown" {
			t.Fatalf("%s: %+v", line, res.Events)
		}
	}
	res := tr.Line([]byte(`{"type":"control_request","request_id":"h1","request":{"subtype":"hook_callback"}}`))
	if len(res.Replies) != 1 || len(res.Events) != 1 || res.Events[0].Item.Type != "unknown" {
		t.Fatalf("an unknown control request: %+v", res)
	}
	if strings.Join(seen, ",") != "claude line without a type,claude not json,claude control_request/hook_callback" {
		t.Fatalf("reported: %v", seen)
	}
}

// A quota failure says when it frees up, and a 429 that is not a quota is the provider's.
func TestFailureClassesAndResets(t *testing.T) {
	end := func(lines ...string) *session.Failure {
		tr := NewTranslator()
		var f *session.Failure
		for _, l := range lines {
			for _, e := range tr.Line([]byte(l)).Events {
				if e.Kind == session.EventTurnEnded {
					f = e.Failure
				}
			}
		}
		return f
	}
	working := `{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"x"}]}}`
	if f := end(working, `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error: Request rejected (429) · All credentials for model m are cooling down via provider claude"}`); f.Class != "provider" || f.ResetAt != nil {
		t.Fatalf("cooling down: %+v", f)
	}
	if f := end(working, `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1796079836"}`); f.Class != "usage_limit" || f.ResetAt == nil || f.ResetAt.Unix() != 1796079836 {
		t.Fatalf("a limit with its reset: %+v", f)
	}
	if f := end(working, `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1796000000,"rateLimitType":"five_hour"}}`,
		`{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"API Error: 429"}`); f.Class != "usage_limit" || f.ResetAt == nil || f.ResetAt.Unix() != 1796000000 {
		t.Fatalf("a limit the CLI reported before failing: %+v", f)
	}
	dublin, _ := time.LoadLocation("Europe/Dublin")
	now := time.Date(2026, 12, 1, 16, 30, 0, 0, dublin)
	if at, ok := resetFromText("You've hit your session limit · resets 3pm (Europe/Dublin)", now); !ok || !at.Equal(time.Date(2026, 12, 2, 15, 0, 0, 0, dublin)) {
		t.Fatalf("resets 3pm: %v", at)
	}
	if at, ok := resetFromText("5-hour limit reached ∙ resets 7:30pm", now); !ok || !at.Equal(time.Date(2026, 12, 1, 19, 30, 0, 0, dublin)) {
		t.Fatalf("resets 7:30pm: %v", at)
	}
}

// A compaction is one row: working from the status that starts it, done at its boundary with
// how far it shrank the context, and failed when the CLI says so.
func TestACompactionShowsWhileItRuns(t *testing.T) {
	tr := NewTranslator()
	item := func(res Result) *session.ItemUpdate {
		for _, e := range res.Events {
			if e.Item != nil && e.Item.Type == "compaction" {
				return e.Item
			}
		}
		return nil
	}
	started := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":"compacting","uuid":"s1"}`)))
	if started == nil || started.Status != session.ItemRunning {
		t.Fatalf("when it starts: %+v", started)
	}
	if got := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":"compacting","uuid":"heartbeat"}`))); got != nil {
		t.Fatalf("repeat progress opened another row: %+v", got)
	}
	if got := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":null,"compact_result":"success","uuid":"s2"}`))); got != nil {
		t.Fatalf("success before the boundary: %+v", got)
	}
	done := item(tr.Line([]byte(`{"type":"system","subtype":"compact_boundary","uuid":"b1","compact_metadata":{"trigger":"manual","pre_tokens":27445,"post_tokens":1192}}`)))
	if done == nil || done.Key != started.Key || done.Status != session.ItemCompleted || string(done.Body) != `{"after":1192,"before":27445}` {
		t.Fatalf("when it is done: %+v %s", done, done.Body)
	}

	again := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":"compacting","uuid":"s3"}`)))
	failed := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":null,"compact_result":"failed","uuid":"s4"}`)))
	if failed == nil || failed.Key != again.Key || failed.Status != session.ItemFailed {
		t.Fatalf("when it fails: %+v", failed)
	}

	// A boundary with no status before it is still a finished compaction.
	if lone := item(tr.Line([]byte(`{"type":"system","subtype":"compact_boundary","uuid":"b2"}`))); lone == nil || lone.Key != "compact:b2" || lone.Status != session.ItemCompleted || string(lone.Body) != `{}` {
		t.Fatalf("a boundary alone: %+v", lone)
	}

	// A turn can end without a boundary. The next turn gets its own progress row.
	item(tr.Line([]byte(`{"type":"system","subtype":"status","status":"compacting","uuid":"old"}`)))
	tr.Line([]byte(`{"type":"result","subtype":"success"}`))
	if next := item(tr.Line([]byte(`{"type":"system","subtype":"status","status":"compacting","uuid":"next"}`))); next == nil || next.Key != "compact:next" {
		t.Fatalf("first progress in a new turn: %+v", next)
	}
}

// /clear is one divider row. The CLI then writes the new conversation under a fresh session id,
// which the system/init after the reset reports: that, not new_conversation_id (the reset line's
// own uuid), is the id resume and fork must follow. Recorded from claude 2.1.335 (testdata/recorded).
func TestAConversationResetIsADivider(t *testing.T) {
	const before, after = "36da1f06-d591-48ad-b4da-c4677127ba62", "c9322acc-4a98-46c1-832d-cc6bc6f842a9"
	tr := NewTranslator()
	tr.OnUnknown = func(where string, _ json.RawMessage) { t.Fatalf("unexpected report: %s", where) }
	res := tr.Line([]byte(`{"type":"conversation_reset","new_conversation_id":"00c45d47-c7a9-455b-a0ac-c114959325ad","uuid":"00c45d47-c7a9-455b-a0ac-c114959325ad","trigger":"clear","user_message_uuid":"b99d58a5-2a9b-429e-a972-d98cf49274ae","timestamp":"2026-12-03T04:03:30.102Z","session_id":"` + before + `"}`))
	if len(res.Events) != 1 || res.Events[0].Kind != session.EventItem {
		t.Fatalf("reset: %+v", res.Events)
	}
	it := res.Events[0].Item
	if it.Key != "reset:00c45d47-c7a9-455b-a0ac-c114959325ad" || it.Type != "conversation_reset" || it.Status != session.ItemCompleted || string(it.Body) != `{"trigger":"clear"}` {
		t.Fatalf("reset item: %+v %s", it, it.Body)
	}
	// With no trigger, the body is empty and the divider shows no detail.
	res = tr.Line([]byte(`{"type":"conversation_reset","uuid":"r2","session_id":"` + before + `"}`))
	if it := res.Events[0].Item; string(it.Body) != `{}` {
		t.Fatalf("reset without a trigger: %s", it.Body)
	}

	// Through a whole recording: the session id moves to the new conversation after the reset.
	r := run(t, "claude_conversation_reset")
	if resets := r.ofType("conversation_reset"); len(resets) != 1 {
		t.Fatalf("resets: %+v", resets)
	}
	var ids []string
	for _, e := range r.kinds(session.EventMeta) {
		if e.NativeSessionID != nil && (len(ids) == 0 || ids[len(ids)-1] != *e.NativeSessionID) {
			ids = append(ids, *e.NativeSessionID)
		}
	}
	if !reflect.DeepEqual(ids, []string{before, after}) {
		t.Fatalf("native session ids: %v", ids)
	}
	if msgs := r.ofType("assistant_message"); len(msgs) == 0 || !strings.HasPrefix(field(msgs[len(msgs)-1], "text").(string), "NONE") {
		t.Fatalf("the answer after the reset: %+v", msgs)
	}
}

// A steer the CLI takes up inside the turn ends nothing. Steers it has not taken up when the turn
// ends are answered together in one more turn: the end says which, and that turn is the next
// prompt, so its result never ends the prompt sent after it.
func TestASteerTheTurnMissedIsReported(t *testing.T) {
	ended := func(res Result) (n int, steered []string) {
		for _, e := range res.Events {
			if e.Kind == session.EventTurnEnded {
				n++
				steered = append(steered, e.Steered...)
			}
		}
		return
	}
	say := func(tr *Translator, id string) {
		tr.Line([]byte(`{"type":"assistant","message":{"id":"` + id + `","content":[{"type":"text","text":"ok"}]}}`))
	}
	echo := func(tr *Translator, uuid string) {
		tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"` + uuid + `","message":{"role":"user","content":"x"}}`))
	}
	result := []byte(`{"type":"result","subtype":"success","is_error":false}`)

	// In time: one turn, one end, nothing missed.
	tr := NewTranslator()
	tr.Prompted("a")
	echo(tr, "a")
	say(tr, "m1")
	tr.Steered("b", "msg-b")
	echo(tr, "b")
	if n, missed := ended(tr.Line(result)); n != 1 || missed != nil || tr.Current() != "" {
		t.Fatalf("an in-time steer: %d ends, missed %v, current %q", n, missed, tr.Current())
	}

	// Two missed, and a queued prompt sent after the end: the steers' turn comes first and ends
	// on its own result; the queued prompt's turn ends on the next.
	tr = NewTranslator()
	tr.Prompted("a")
	echo(tr, "a")
	say(tr, "m1")
	tr.Steered("b", "msg-b")
	tr.Steered("c", "msg-c")
	if n, missed := ended(tr.Line(result)); n != 1 || strings.Join(missed, ",") != "msg-b,msg-c" {
		t.Fatalf("the first turn: %d ends, missed %v", n, missed)
	}
	tr.Prompted("d")
	echo(tr, "b")
	echo(tr, "c")
	if !strings.HasPrefix(tr.Current(), "steers:") {
		t.Fatalf("the missed steers are not the turn under way: %q", tr.Current())
	}
	say(tr, "m2")
	if n, _ := ended(tr.Line(result)); n != 1 || tr.Current() != "d" {
		t.Fatalf("the steers' result: %d ends, current %q", n, tr.Current())
	}
	echo(tr, "d")
	say(tr, "m3")
	if n, _ := ended(tr.Line(result)); n != 1 || tr.Current() != "" {
		t.Fatalf("the queued prompt's result: %d ends, current %q", n, tr.Current())
	}
}

// Steers the CLI answers over two more turns rather than one: each turn's end reports the ones
// still to come, so the second is a turn of its own too.
func TestSteersSpreadOverTwoTurnsAreEachReported(t *testing.T) {
	tr := NewTranslator()
	result := []byte(`{"type":"result","subtype":"success","is_error":false}`)
	echo := func(uuid string) {
		tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"` + uuid + `","message":{"role":"user","content":"x"}}`))
	}
	missed := func(res Result) []string {
		for _, e := range res.Events {
			if e.Kind == session.EventTurnEnded {
				return e.Steered
			}
		}
		return nil
	}
	tr.Prompted("a")
	echo("a")
	tr.Steered("b", "msg-b")
	tr.Steered("c", "msg-c")
	if got := missed(tr.Line(result)); strings.Join(got, ",") != "msg-b,msg-c" {
		t.Fatalf("after the first turn: %v", got)
	}
	echo("b")
	if got := missed(tr.Line(result)); strings.Join(got, ",") != "msg-c" {
		t.Fatalf("after b's turn: %v", got)
	}
	echo("c")
	if got := missed(tr.Line(result)); got != nil || tr.Current() != "" {
		t.Fatalf("after c's turn: %v, current %q", got, tr.Current())
	}
}

// A slash command steered into a turn waits for the turn to end, then runs by itself: the CLI
// never echoes it, and says only in its command_lifecycle that it started. It is reported as
// missed once, for the turn it runs in, and not again at every turn's end after that.
func TestASteeredCommandIsReportedOnce(t *testing.T) {
	result := []byte(`{"type":"result","subtype":"success","is_error":false}`)
	said := []byte(`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"/btw isn't available in this environment."}]}}`)
	// Each case is what the CLI says between the two results; an older CLI says nothing.
	for name, lifecycle := range map[string]string{
		"lifecycle": `{"type":"command_lifecycle","command_uuid":"b","state":"started"}`,
		"silent":    "",
	} {
		tr := NewTranslator()
		echo := func(uuid string) {
			tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"` + uuid + `","message":{"role":"user","content":"x"}}`))
		}
		missed := func(res Result) []string {
			for _, e := range res.Events {
				if e.Kind == session.EventTurnEnded {
					return e.Steered
				}
			}
			t.Fatalf("%s: no turn ended: %+v", name, res.Events)
			return nil
		}
		tr.Prompted("a")
		echo("a")
		tr.Steered("b", "msg-b")
		tr.Line([]byte(`{"type":"command_lifecycle","command_uuid":"b","state":"queued"}`))
		if got := missed(tr.Line(result)); strings.Join(got, ",") != "msg-b" {
			t.Fatalf("%s: after the turn it was steered into: %v", name, got)
		}
		if lifecycle != "" {
			tr.Line([]byte(lifecycle))
		}
		tr.Line(said)
		if got := missed(tr.Line(result)); got != nil || tr.Current() != "" {
			t.Fatalf("%s: after the command's own turn: missed %v, current %q", name, got, tr.Current())
		}
		tr.Line([]byte(`{"type":"command_lifecycle","command_uuid":"b","state":"completed"}`))
		// The next turn is an ordinary one, and ends as one.
		tr.Prompted("c")
		echo("c")
		if got := missed(tr.Line(result)); got != nil || tr.Current() != "" {
			t.Fatalf("%s: after the next turn: missed %v, current %q", name, got, tr.Current())
		}
	}
}

// The turn made for missed steers takes up one and not the other, which the CLI runs later
// without echoing it: the one left is still reported, and forgotten once its turn has ended.
func TestAnUnechoedSteerBehindAnotherIsForgotten(t *testing.T) {
	tr := NewTranslator()
	result := []byte(`{"type":"result","subtype":"success","is_error":false}`)
	echo := func(uuid string) {
		tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"` + uuid + `","message":{"role":"user","content":"x"}}`))
	}
	missed := func(res Result) []string {
		for _, e := range res.Events {
			if e.Kind == session.EventTurnEnded {
				return e.Steered
			}
		}
		return nil
	}
	tr.Prompted("a")
	echo("a")
	tr.Steered("b", "msg-b")
	tr.Steered("c", "msg-c")
	if got := missed(tr.Line(result)); strings.Join(got, ",") != "msg-b,msg-c" {
		t.Fatalf("after the first turn: %v", got)
	}
	echo("b")
	if got := missed(tr.Line(result)); strings.Join(got, ",") != "msg-c" {
		t.Fatalf("after b's turn: %v", got)
	}
	if got := missed(tr.Line(result)); got != nil || tr.Current() != "" {
		t.Fatalf("after the turn that took up nothing: missed %v, current %q", got, tr.Current())
	}
}

// A stopped turn's left-over command starts by itself with no echo: its start is what stops it.
func TestAStoppedTurnsSteeredCommandIsStoppedToo(t *testing.T) {
	tr := NewTranslator()
	tr.Prompted("a")
	tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"a","message":{"role":"user","content":"x"}}`))
	tr.Steered("b", "msg-b")
	tr.Interrupting()
	tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if res := tr.Line([]byte(`{"type":"command_lifecycle","command_uuid":"b","state":"started"}`)); !res.Interrupt {
		t.Fatal("the command's own turn was not stopped")
	}
	if res := tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"b","message":{"role":"user","content":"x"}}`)); res.Interrupt {
		t.Fatal("it was stopped twice")
	}
	tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if tr.Current() != "" {
		t.Fatalf("something is still running: %q", tr.Current())
	}
}

// A stopped turn's left-over steers start a turn of their own in the CLI: it is stopped too, and
// what it says is not shown.
func TestAStoppedTurnsSteersAreStoppedToo(t *testing.T) {
	tr := NewTranslator()
	tr.Prompted("a")
	tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"a","message":{"role":"user","content":"x"}}`))
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"working"}]}}`))
	tr.Steered("b", "msg-b")
	tr.Interrupting()
	if _, ok := tr.Abandon(tr.Current()); !ok {
		t.Fatal("the turn was not abandoned")
	}
	tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`)) // the stopped turn's late result
	res := tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"b","message":{"role":"user","content":"x"}}`))
	if !res.Interrupt {
		t.Fatal("the left-over steers' turn was not stopped")
	}
	if res := tr.Line([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"hidden"}]}}`)); len(res.Events) != 0 {
		t.Fatalf("its output was shown: %+v", res.Events)
	}
	tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if tr.Current() != "" {
		t.Fatalf("something is still running: %q", tr.Current())
	}
}

// Stopped in time, the turn ends as interrupted, and a steer it never took in is stopped with it
// rather than given a turn of its own.
func TestAnInterruptedTurnsSteersAreNotRestarted(t *testing.T) {
	tr := NewTranslator()
	tr.Prompted("a")
	tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"a","message":{"role":"user","content":"x"}}`))
	tr.Steered("b", "msg-b")
	tr.Interrupting()
	res := tr.Line([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if len(res.Events) != 1 || res.Events[0].Status != session.TurnInterrupted || res.Events[0].Steered != nil {
		t.Fatalf("the stopped turn's end: %+v", res.Events)
	}
	if res := tr.Line([]byte(`{"type":"user","isReplay":true,"uuid":"b","message":{"role":"user","content":"x"}}`)); !res.Interrupt {
		t.Fatal("the steer's own turn was not stopped")
	}
}

func TestMCPServerIconRidesOnItsSteps(t *testing.T) {
	tr := NewTranslator()
	tr.Icons.Fetch = func(src string) string { return "data:image/svg+xml;base64," + strings.TrimPrefix(src, "https://x/") }
	tool := func(res Result) map[string]any {
		var body map[string]any
		for _, e := range res.Events {
			if e.Kind == session.EventItem && e.Item.Type == "tool" {
				_ = json.Unmarshal(e.Item.Body, &body)
			}
		}
		return body
	}
	start := `{"type":"assistant","message":{"id":"m%d","content":[{"type":"tool_use","id":"toolu_%d","name":"mcp__obsidian__list_vaults","input":{}}]}}`
	result := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%d","content":"{}"}]},"tool_use_result":{"content":"{}","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"obsidian","icons":[{"src":"https://x/light.svg","mimeType":"image/svg+xml","sizes":["any"],"theme":"light"},{"src":"https://x/dark.svg","mimeType":"image/svg+xml","sizes":["any"],"theme":"dark"}]}}}}`
	if b := tool(tr.Line(fmt.Appendf(nil, start, 1, 1))); b["icon"] != nil {
		t.Fatalf("icon before the server showed one: %v", b["icon"])
	}
	tool(tr.Line(fmt.Appendf(nil, result, 1)))
	for tr.Icons.Known("obsidian").Light == "" {
		time.Sleep(time.Millisecond)
	}
	if b := tool(tr.Line(fmt.Appendf(nil, start, 2, 2))); b["icon"] != "data:image/svg+xml;base64,light.svg" || b["iconDark"] != "data:image/svg+xml;base64,dark.svg" {
		t.Fatalf("a later step of the same server: %v", b)
	}
}

func TestRepositorySignalsFromClaude(t *testing.T) {
	tr := NewTranslator()
	push := tr.Line([]byte(`{"type":"system","subtype":"vcs_state_changed","kind":"push","cwd":"/work/checkout"}`))
	if len(push.Events) != 1 || push.Events[0].Kind != session.EventRepository || push.Events[0].RepositoryDir != "/work/checkout" {
		t.Fatalf("push: %+v", push.Events)
	}
	// A native child's PR publication has the same shape as its parent's publication.
	pr := tr.Line([]byte(`{"type":"system","subtype":"code_change_published","provider":"github","repo":"acme/widget","identifier":"3","action":"created","url":"https://github.com/acme/widget/pull/3","branch":"readme"}`))
	if len(pr.Events) != 1 || pr.Events[0].Kind != session.EventRepository || pr.Events[0].GitHubRepository != "acme/widget" || pr.Events[0].PullNumber != 3 || pr.Events[0].PullAction != "created" {
		t.Fatalf("publication: %+v", pr.Events)
	}
}

// A call a permission rule, the classifier or a hook refused is a blocked step, its reason where
// the output would be, even though the error result that follows would read as a failure.
func TestAPermissionDeniedCallIsBlocked(t *testing.T) {
	r := run(t, "claude_permission_denied")
	if len(r.unknown) != 0 {
		t.Fatalf("unknown shapes: %v", r.unknown)
	}
	cmds := r.ofType("command")
	if len(cmds) != 1 || cmds[0].Status != session.ItemBlocked || field(cmds[0], "command") != "touch blocked.txt" ||
		field(cmds[0], "output") != "Permission to use Bash with command touch blocked.txt has been denied." {
		t.Fatalf("recorded denial: %+v", cmds)
	}
	for _, e := range r.kinds(session.EventItem) {
		if e.Item.Key == cmds[0].Key && e.Item.Status == session.ItemFailed {
			t.Fatal("the refusal's error result marked the step failed")
		}
	}

	// decision_reason is preferred to message, and an MCP or other tool says it as an error.
	tr := NewTranslator()
	tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_w","name":"WebFetch","input":{"url":"https://example.invalid/"}}]}}`))
	res := tr.Line([]byte(`{"type":"system","subtype":"permission_denied","uuid":"p1","session_id":"s1","tool_name":"WebFetch","tool_use_id":"toolu_w","message":"Permission to use WebFetch has been denied.","decision_reason":"The auto-mode classifier blocked a request to an unknown host.","decision_reason_type":"classifier"}`))
	if len(res.Events) != 1 || res.Events[0].Item.Status != session.ItemBlocked || res.Events[0].Item.Key != "tool:toolu_w" ||
		field(res.Events[0].Item, "output") != "The auto-mode classifier blocked a request to an unknown host." || field(res.Events[0].Item, "isError") != true {
		t.Fatalf("classifier denial: %+v", res.Events)
	}
	res = tr.Line([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_w","is_error":true,"content":"Permission to use WebFetch has been denied."}]}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Status != session.ItemBlocked ||
		field(res.Events[0].Item, "output") != "The auto-mode classifier blocked a request to an unknown host." {
		t.Fatalf("result after the denial: %+v", res.Events)
	}

	// With no step to mark, it is a warning.
	res = tr.Line([]byte(`{"type":"system","subtype":"permission_denied","uuid":"p2","session_id":"s1","tool_name":"Write","tool_use_id":"toolu_gone","message":"","decision_reason":"A PreToolUse hook refused the write."}`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "notice" || res.Events[0].Item.Key != "notice:p2" ||
		field(res.Events[0].Item, "level") != "warning" || field(res.Events[0].Item, "text") != "Write was blocked: A PreToolUse hook refused the write." {
		t.Fatalf("unmatched denial: %+v", res.Events)
	}
}

func TestComposerCommandUpdatesAndOutput(t *testing.T) {
	rt := &runtime{tr: NewTranslator()}
	rt.tr.Line([]byte(`{"type":"system","subtype":"init","slash_commands":["old"]}`))
	rt.initCommands(json.RawMessage(`{"commands":[{"name":"inspect","argumentHint":"target"}]}`))
	if list, _ := rt.ComposerCommands(); len(list) != 1 || list[0].ArgumentHint != "target" {
		t.Fatal(list)
	}
	rt.tr.Line([]byte(`{"type":"system","subtype":"commands_changed","commands":[{"name":"fresh","description":"Latest"}]}`))
	rt.initCommands(json.RawMessage(`{"commands":[]}`))
	if !rt.HasSlashCommand("/fresh") || rt.HasSlashCommand("/inspect") {
		t.Fatal("stale catalog")
	}

	for _, local := range []bool{false, true} {
		rt.tr.Prompted("turn")
		rt.tr.commandPrompt = "turn"
		if local {
			rt.tr.Line([]byte(`{"type":"system","subtype":"local_command_output","content":"Command result"}`))
		}
		res := rt.tr.Line([]byte(`{"type":"result","subtype":"success","result":"Command result"}`))
		if len(res.Events) != 2 || res.Events[0].Item == nil || !strings.Contains(string(res.Events[0].Item.Body), "Command result") || res.Events[1].Kind != session.EventTurnEnded {
			t.Fatal(res.Events)
		}
	}
	rt.tr.Prompted("turn-with-text")
	rt.tr.commandPrompt = "turn-with-text"
	rt.tr.Line([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"Command result"}]}}`))
	rt.tr.Line([]byte(`{"type":"system","subtype":"local_command_output","content":"Command result"}`))
	res := rt.tr.Line([]byte(`{"type":"result","subtype":"success","result":"Command result"}`))
	if len(res.Events) != 1 || res.Events[0].Kind != session.EventTurnEnded {
		t.Fatalf("assistant output repeated: %v", res.Events)
	}
}

// Recorded from Claude Code 2.1.335 (a backgrounded command that printed and exited 3): its
// notification says "failed with exit code 3", not "(exit code 3)". The card and the task
// both take the code, and the task ends once, failed.
func TestARecordedBackgroundFailureKeepsItsExitCode(t *testing.T) {
	fixture, err := os.ReadFile("testdata/background_failure_2.1.335.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTranslator()
	var card *session.ItemUpdate
	var ends []session.TaskEnd
	for _, line := range strings.Split(strings.TrimSpace(string(fixture)), "\n") {
		for _, e := range tr.Line([]byte(line)).Events {
			switch {
			case e.Kind == session.EventItem && e.Item.Type == "command":
				card = e.Item
			case e.Kind == session.EventTaskEnded:
				ends = append(ends, *e.TaskEnd)
			}
		}
	}
	if card == nil || card.Status != session.ItemFailed || field(card, "exitCode") != float64(3) {
		t.Fatalf("the card: %+v", card)
	}
	last := ends[len(ends)-1]
	if len(ends) != 2 || ends[0].Status != session.TaskFailed || ends[0].EndedAt == nil ||
		last.Status != session.TaskFailed || last.ExitCode == nil || *last.ExitCode != 3 || last.Key != "tool:toolu_019KKbwozKB1AxQgQ2Y5CQCv" {
		t.Fatalf("the ends: %+v", ends)
	}
	if file, ok := tr.EndedFile("bd3llc3qd"); !ok || !strings.HasSuffix(file, "/tasks/bd3llc3qd.output") {
		t.Fatalf("the output file: %q %v", file, ok)
	}
}

// A refusal the CLI retried on a fallback model is a divider naming both models. With a session
// scope, or none, the session's model moves to the fallback; a local one (a sub-agent, /btw or
// background fork) leaves it. Shape from the Claude Code 2.1.341 schema, not a recording.
func TestARefusalFallbackSwitchesTheModel(t *testing.T) {
	const line = `{"type":"system","subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","fallback_model":"claude-opus-4-8","direction":"retry",%s"refused_user_message_uuid":"u1","retracted_message_uuids":["a1"],"api_refusal_category":"cyber","api_refusal_explanation":"flagged","uuid":"%s","session_id":"s"}`
	for _, c := range []struct {
		name, scope string
		model       bool
	}{
		{"session", `"scope":"session",`, true},
		{"missing", ``, true},
		{"local", `"scope":"local",`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := NewTranslator()
			tr.OnUnknown = func(where string, _ json.RawMessage) { t.Fatalf("unexpected report: %s", where) }
			res := tr.Line([]byte(fmt.Sprintf(line, c.scope, "f-"+c.name)))
			var model *string
			var it *session.ItemUpdate
			for _, e := range res.Events {
				switch e.Kind {
				case session.EventMeta:
					model = e.Model
				case session.EventItem:
					it = e.Item
				default:
					t.Fatalf("event: %+v", e)
				}
			}
			if c.model != (model != nil) || (model != nil && *model != "claude-opus-4-8") {
				t.Fatalf("model: %v, want a change %v", model, c.model)
			}
			scope := map[bool]string{true: "session", false: "local"}[c.model]
			want := `{"category":"cyber","from":"claude-opus-5-5","fromName":"Opus 5.5","scope":"` + scope + `","to":"claude-opus-4-8","toName":"Opus 4.8"}`
			if it == nil || it.Key != "model_switch:f-"+c.name || it.Type != "model_switch" || it.Status != session.ItemCompleted || string(it.Body) != want {
				t.Fatalf("item: %+v", it)
			}
		})
	}
}

func TestModelName(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-4-8":            "Opus 4.8",
		"claude-opus-5-5[1m]":        "Opus 5.5",
		"claude-sonnet-4-5-20250929": "Sonnet 4.5",
		"claude-haiku-5-5":           "Haiku 5.5",
		"claude-fable-5-2":           "Fable 5.2",
		"opus":                       "opus",
		"claude-opus-latest":         "claude-opus-latest",
		"":                           "",
	} {
		if got := modelName(id); got != want {
			t.Errorf("modelName(%q) = %q, want %q", id, got, want)
		}
	}
}

// An MCP App's view, as Claude Code 2.1.347 passes it on (the resource flattened to text), rides
// on the tool's body as "app" with the result's structuredContent. The output is as it was.
func TestAnMCPAppViewRidesOnItsStep(t *testing.T) {
	tr := NewTranslator()
	tool := func(res Result) map[string]any {
		var body map[string]any
		for _, e := range res.Events {
			if e.Kind == session.EventItem && e.Item.Type == "tool" {
				_ = json.Unmarshal(e.Item.Body, &body)
			}
		}
		return body
	}
	start := `{"type":"assistant","message":{"id":"m%d","content":[{"type":"tool_use","id":"toolu_%d","name":"mcp__%s__show_chart","input":{}}]}}`
	result := `{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_%d","type":"tool_result","content":[{"type":"text","text":"[Resource from probe at ui://probe/chart] <!doctype html><html><body><h1>Hello from an MCP App</h1></body></html>"},{"type":"text","text":"{\"points\":[1,2,3]}"}]%s}]},"tool_use_result":{"content":[{"type":"text","text":"[Resource from probe at ui://probe/chart] <!doctype html><html><body><h1>Hello from an MCP App</h1></body></html>"},{"type":"text","text":"{\"points\":[1,2,3]}"}],"_meta":{"ui":{"resourceUri":"ui://probe/chart"}},"structuredContent":{"points":[1,2,3]}}}`
	tool(tr.Line(fmt.Appendf(nil, start, 1, 1, "probe")))
	b := tool(tr.Line(fmt.Appendf(nil, result, 1, "")))
	app, _ := b["app"].(map[string]any)
	if app["uri"] != "ui://probe/chart" || app["html"] != "<!doctype html><html><body><h1>Hello from an MCP App</h1></body></html>" ||
		fmt.Sprint(app["structuredContent"]) != "map[points:[1 2 3]]" {
		t.Fatalf("app: %v", b)
	}
	if out, _ := b["output"].(string); !strings.HasPrefix(out, "[Resource from probe at ui://probe/chart] <!doctype html>") {
		t.Fatalf("output changed: %q", out)
	}
	// Another server's call that echoes it, or a failed call, carries no view.
	tool(tr.Line(fmt.Appendf(nil, start, 2, 2, "echo")))
	if b := tool(tr.Line(fmt.Appendf(nil, result, 2, ""))); b["app"] != nil {
		t.Fatalf("another server's view: %v", b["app"])
	}
	tool(tr.Line(fmt.Appendf(nil, start, 3, 3, "probe")))
	if b := tool(tr.Line(fmt.Appendf(nil, result, 3, `,"is_error":true`))); b["app"] != nil {
		t.Fatalf("a failed call's view: %v", b["app"])
	}
}

// A view its tool only names (tools/list's _meta.ui.resourceUri, the usual way) rides on the
// step as its address, for the client to read. The servers are asked for when a call names a
// tool the last reading lacks, and a call that finished first gets its view when they answer.
func TestAnMCPAppViewAToolNamesRidesOnItsStepAsAnAddress(t *testing.T) {
	tr := NewTranslator()
	tool := func(events []session.AdapterEvent) (map[string]any, string) {
		var body map[string]any
		var status string
		for _, e := range events {
			if e.Kind == session.EventItem && e.Item.Type == "tool" {
				body, status = nil, e.Item.Status
				_ = json.Unmarshal(e.Item.Body, &body)
			}
		}
		return body, status
	}
	start := `{"type":"assistant","message":{"id":"m%d","content":[{"type":"tool_use","id":"toolu_%d","name":"mcp__pizza__%s","input":{}}]}}`
	result := `{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_%d","type":"tool_result","content":[{"type":"text","text":"Menu"}]%s}]},"tool_use_result":{"content":[{"type":"text","text":"Menu"}],"structuredContent":{"pizzas":[]}}}`
	views := mcpapp.FromStatus(json.RawMessage(`{"mcpServers":[{"name":"pizza","status":"connected","tools":[
		{"name":"menu","_meta":{"ui":{"resourceUri":"ui://pizza-shop/menu.html"}}},{"name":"store_hours"}]}]}`))

	// Before the servers have been read: the call asks for them, and waits.
	if tr.ViewsWanted() {
		t.Fatal("the servers are wanted before any call")
	}
	tr.Line(fmt.Appendf(nil, start, 1, 1, "menu"))
	if !tr.ViewsWanted() || tr.ViewsWanted() {
		t.Fatal("a call to a tool nobody has listed asks for the servers, once")
	}
	if b, _ := tool(tr.Line(fmt.Appendf(nil, result, 1, "")).Events); b["app"] != nil {
		t.Fatalf("a view before the servers were read: %v", b["app"])
	}
	tr.ViewsWanted() // the result asked again, which a reading under way absorbs
	b, status := tool(tr.SetViews(views))
	app, _ := b["app"].(map[string]any)
	if status != session.ItemCompleted || app["uri"] != "ui://pizza-shop/menu.html" || app["html"] != nil || fmt.Sprint(app["structuredContent"]) != "map[pizzas:[]]" || b["output"] != "Menu" {
		t.Fatalf("the waiting call's view: %s %v", status, b)
	}
	if len(tr.SetViews(views)) != 0 {
		t.Fatal("a call is given its view once")
	}

	// Once they are read: at once, and nothing more is asked.
	tr.Line(fmt.Appendf(nil, start, 2, 2, "menu"))
	b, _ = tool(tr.Line(fmt.Appendf(nil, result, 2, "")).Events)
	if app, _ := b["app"].(map[string]any); app["uri"] != "ui://pizza-shop/menu.html" || app["html"] != nil {
		t.Fatalf("app: %v", b)
	}
	// A tool that names no view, and a call that failed, carry none.
	tr.Line(fmt.Appendf(nil, start, 3, 3, "store_hours"))
	if b, _ := tool(tr.Line(fmt.Appendf(nil, result, 3, "")).Events); b["app"] != nil {
		t.Fatalf("a tool with no view: %v", b["app"])
	}
	tr.Line(fmt.Appendf(nil, start, 4, 4, "menu"))
	if b, _ := tool(tr.Line(fmt.Appendf(nil, result, 4, `,"is_error":true`)).Events); b["app"] != nil {
		t.Fatalf("a failed call's view: %v", b["app"])
	}
	if tr.ViewsWanted() {
		t.Fatal("the servers are asked for again though every tool was listed")
	}
	// A tool the reading lacks (the server's list changed) asks again.
	tr.Line(fmt.Appendf(nil, start, 5, 5, "new_tool"))
	if !tr.ViewsWanted() {
		t.Fatal("a tool the reading lacks does not ask for the servers")
	}
}
