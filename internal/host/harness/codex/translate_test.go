package codex

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// replay is a real app-server session, recorded on its stdio, run through the translator.
type replay struct {
	events   []session.AdapterEvent
	items    map[string]session.ItemUpdate // as each item last stood
	order    []string
	unknown  []string
	mismatch []string
	limits   int
}

func run(t *testing.T, name string) *replay {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "recorded", name+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &replay{items: map[string]session.ItemUpdate{}}
	tr := NewTranslator()
	tr.OnUnknown = func(where string, _ json.RawMessage) { r.unknown = append(r.unknown, where) }
	tr.OnRateLimits = func(json.RawMessage) { r.limits++ }
	decision := map[string]string{"approve": "accept", "patch": "accept", "decline": "decline"}[name]
	lastRequest := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var rec struct {
			Dir   string          `json:"dir"`
			Frame json.RawMessage `json:"frame"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		if rec.Dir == "out" {
			var out struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
			}
			_ = json.Unmarshal(rec.Frame, &out)
			if out.Method == "" && lastRequest != "" {
				// What the recorded client answered: ours must come out the same.
				reply, ok := tr.Answer(lastRequest, session.Answer{Decision: decision})
				if !ok {
					r.mismatch = append(r.mismatch, "no open request to answer")
					continue
				}
				got, _ := json.Marshal(reply)
				var a, b any
				_ = json.Unmarshal(got, &a)
				_ = json.Unmarshal(rec.Frame, &b)
				if !reflect.DeepEqual(a, b) {
					r.mismatch = append(r.mismatch, "answered "+string(got)+", the recording has "+string(rec.Frame))
				}
				lastRequest = ""
			}
			continue
		}
		res := tr.Frame(rec.Frame)
		if res.Response != nil && tr.ThreadID() == "" {
			var opened struct {
				Thread struct{ ID string }
			}
			if json.Unmarshal(res.Response.Result, &opened) == nil && opened.Thread.ID != "" {
				tr.SetThread(opened.Thread.ID)
			}
		}
		for _, reply := range res.Replies {
			b, _ := json.Marshal(reply)
			r.mismatch = append(r.mismatch, "refused a request: "+string(b))
		}
		for _, e := range res.Events {
			r.events = append(r.events, e)
			switch e.Kind {
			case session.EventItem:
				if _, seen := r.items[e.Item.Key]; !seen {
					r.order = append(r.order, e.Item.Key)
				}
				r.items[e.Item.Key] = *e.Item
			case session.EventRequestOpened:
				lastRequest = e.Request.Key
			}
		}
	}
	return r
}

func (r *replay) kinds(kind string) (out []session.AdapterEvent) {
	for _, e := range r.events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return
}

func (r *replay) of(typ string) (out []session.ItemUpdate) {
	for _, k := range r.order {
		if r.items[k].Type == typ {
			out = append(out, r.items[k])
		}
	}
	return
}

func body(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRecordingsTranslateCleanly(t *testing.T) {
	for _, name := range []string{"approve", "decline", "patch", "subagent"} {
		r := run(t, name)
		if len(r.unknown) != 0 {
			t.Errorf("%s: no mapping for %v", name, r.unknown)
		}
		if len(r.mismatch) != 0 {
			t.Errorf("%s: %v", name, r.mismatch)
		}
		started, ended := len(r.kinds(session.EventTurnStarted)), r.kinds(session.EventTurnEnded)
		if started == 0 || started != len(ended) {
			t.Errorf("%s: %d turns started, %d ended", name, started, len(ended))
		}
		for _, e := range ended {
			if e.Status != session.TurnCompleted || e.Usage == nil || e.Usage.Input == 0 {
				t.Errorf("%s: a turn ended as %+v", name, e)
			}
		}
		for key, item := range r.items {
			if item.Status == session.ItemRunning {
				t.Errorf("%s: %s %s was left running", name, item.Type, key)
			}
		}
		if r.limits == 0 {
			t.Errorf("%s: the account's limits were not passed on", name)
		}
	}
}

func TestAnApprovedCommand(t *testing.T) {
	r := run(t, "approve")
	asked := r.kinds(session.EventRequestOpened)
	if len(asked) != 1 || asked[0].Request.Kind != "command" || asked[0].Request.Answer != session.AnswerLive {
		t.Fatalf("requests: %+v", asked)
	}
	if got := body(t, asked[0].Request.Detail)["command"]; got != "echo outpost-ok > proof.txt" {
		t.Fatalf("the command shown for approval: %v", got)
	}
	// The app-server offered three answers for this command; those are the ones on offer.
	var decisions []string
	for _, o := range asked[0].Request.Options {
		decisions = append(decisions, o.Decision+":"+o.Label)
	}
	if strings.Join(decisions, ",") != "accept:Allow,accept_session:Always allow this command,cancel:Deny and stop" {
		t.Fatalf("the options: %v", decisions)
	}
	cmds := r.of("command")
	if len(cmds) != 1 || cmds[0].Status != session.ItemCompleted || body(t, cmds[0].Body)["command"] != "echo outpost-ok > proof.txt" {
		t.Fatalf("commands: %+v", cmds)
	}
	said := r.of("assistant_message")
	last := body(t, said[len(said)-1].Body)
	if last["text"] != "outpost-ok" && !strings.Contains(strings.ToLower(last["text"].(string)), "outpost-ok") {
		t.Fatalf("the last thing said: %v", last)
	}
	if last["streaming"] != false {
		t.Fatal("a finished message is still marked as streaming")
	}
	// Text arrives a word at a time and is the whole message each time.
	var streamed int
	for _, e := range r.kinds(session.EventItem) {
		if e.Item.Type == "assistant_message" && e.Item.Status == session.ItemRunning {
			streamed++
		}
	}
	if streamed < 5 {
		t.Fatalf("only %d streaming updates", streamed)
	}
	// The context meter moves.
	var usage *session.ContextUsage
	for _, e := range r.kinds(session.EventMeta) {
		if e.ContextUsage != nil {
			usage = e.ContextUsage
		}
	}
	if usage == nil || usage.Used == 0 || usage.Window < usage.Used {
		t.Fatalf("context usage: %+v", usage)
	}
}

func TestADeclinedCommand(t *testing.T) {
	r := run(t, "decline")
	cmds := r.of("command")
	if len(cmds) != 1 || cmds[0].Status != session.ItemDeclined {
		t.Fatalf("a declined command: %+v", cmds)
	}
}

func TestAFileChange(t *testing.T) {
	r := run(t, "patch")
	var asked []session.AdapterEvent
	for _, e := range r.kinds(session.EventRequestOpened) {
		if e.Request.Kind == "file_change" {
			asked = append(asked, e)
		}
	}
	if len(asked) != 1 {
		t.Fatalf("%d requests to change a file", len(asked))
	}
	if paths := body(t, asked[0].Request.Detail)["paths"].([]any); len(paths) != 1 || paths[0] != "/work/notes.md" {
		t.Fatalf("the paths shown for approval: %v", paths)
	}
	changes := r.of("file_change")
	if len(changes) != 1 || changes[0].Status != session.ItemCompleted {
		t.Fatalf("file changes: %+v", changes)
	}
	c := body(t, changes[0].Body)["changes"].([]any)[0].(map[string]any)
	if c["path"] != "/work/notes.md" || c["kind"] != "add" || c["diff"] != "hello\n" {
		t.Fatalf("the change: %v", c)
	}
}

func TestAnswers(t *testing.T) {
	ask := func(method, params string) (*Translator, string) {
		tr := NewTranslator()
		res := tr.Frame([]byte(`{"id":7,"method":"` + method + `","params":` + params + `}`))
		if len(res.Events) != 1 || res.Events[0].Kind != session.EventRequestOpened {
			t.Fatalf("%s: %+v", method, res)
		}
		return tr, res.Events[0].Request.Key
	}
	reply := func(tr *Translator, key string, a session.Answer) string {
		v, ok := tr.Answer(key, a)
		if !ok {
			t.Fatal("not open")
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	tr, key := ask("item/tool/requestUserInput", `{"questions":[{"id":"db","header":"Storage","question":"Which?","isOther":true,"options":[{"label":"SQLite","description":"local"}]}]}`)
	if got := reply(tr, key, session.Answer{Decision: "accept", Answers: map[string][]string{"db": {"SQLite"}}}); got != `{"id":7,"result":{"answers":{"db":{"answers":["SQLite"]}}}}` {
		t.Fatalf("a question: %s", got)
	}
	if _, again := tr.Answer(key, session.Answer{Decision: "accept"}); again {
		t.Fatal("a request was answered twice")
	}
	tr, key = ask("mcpServer/elicitation/request", `{"serverName":"github","mode":"url","message":"Sign in","url":"https://example.invalid","elicitationId":"e1"}`)
	if got := reply(tr, key, session.Answer{Decision: "accept"}); got != `{"id":7,"result":{"_meta":null,"action":"accept","content":null}}` {
		t.Fatalf("an elicitation: %s", got)
	}
	tr, key = ask("item/permissions/requestApproval", `{"cwd":"/w","reason":"needs the network","permissions":{"network":{"enabled":true},"fileSystem":null}}`)
	if got := reply(tr, key, session.Answer{Decision: "accept_session"}); got != `{"id":7,"result":{"permissions":{"network":{"enabled":true}},"scope":"session"}}` {
		t.Fatalf("a permissions grant: %s", got)
	}
	tr, key = ask("item/commandExecution/requestApproval", `{"command":"make","cwd":"/w"}`)
	if got := reply(tr, key, session.Answer{Decision: "accept_session"}); got != `{"id":7,"result":{"decision":"acceptForSession"}}` {
		t.Fatalf("allow for the session: %s", got)
	}
	// Something no client of ours can do is refused, not left hanging.
	res := NewTranslator().Frame([]byte(`{"id":9,"method":"attestation/generate","params":{}}`))
	// It is also put in the conversation as an unknown shape, not dropped.
	if len(res.Replies) != 1 || len(res.Events) != 1 || res.Events[0].Item == nil || res.Events[0].Item.Type != "unknown" ||
		body(t, res.Events[0].Item.Body)["where"] != "request attestation/generate" {
		t.Fatalf("an unsupported request: %+v", res)
	}
}

func TestAFailedTurnSaysWhy(t *testing.T) {
	tr := NewTranslator()
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u","status":"inProgress"}}}`))
	tr.Frame([]byte(`{"method":"error","params":{"threadId":"t","turnId":"u","willRetry":true,"error":{"message":"retrying","codexErrorInfo":"serverOverloaded"}}}`))
	res := tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded","additionalDetails":null}}}}`))
	if len(res.Events) != 1 || res.Events[0].Status != session.TurnFailed || res.Events[0].Failure.Class != "usage_limit" {
		t.Fatalf("a usage limit: %+v", res.Events)
	}
	if tr.InTurn() {
		t.Fatal("still in a turn")
	}
}

// A sub-agent runs in a thread of its own on the same process. It is one card in the
// conversation that started it, with what it did inside and what it said as its result; its
// turns are not the session's turns.
func TestASubAgent(t *testing.T) {
	r := run(t, "subagent")
	if started, ended := len(r.kinds(session.EventTurnStarted)), len(r.kinds(session.EventTurnEnded)); started != 1 || ended != 1 {
		t.Fatalf("%d turns started and %d ended; the sub-agent's turn was counted", started, ended)
	}
	agents := r.of("subagent")
	if len(agents) != 1 || agents[0].Status != session.ItemCompleted {
		t.Fatalf("sub-agents: %+v", agents)
	}
	b := body(t, agents[0].Body)
	if b["title"] != "Count to five" || b["result"] != "1, 2, 3, 4, 5" || b["agentType"] == "" {
		t.Fatalf("the card: %v", b)
	}
	var inside, outside int
	for _, k := range r.order {
		if it := r.items[k]; it.Type == "assistant_message" {
			if it.ParentKey == agents[0].Key {
				inside++
			} else if it.ParentKey == "" {
				outside++
			}
		}
	}
	if inside != 1 || outside != 2 {
		t.Fatalf("%d messages inside the sub-agent and %d outside", inside, outside)
	}
}

// When Codex does pass on what a sub-agent is told, it is drawn in the sub-agent's conversation.
func TestAMessageToASubAgent(t *testing.T) {
	tr := NewTranslator()
	tr.SetThread("main")
	tr.Frame([]byte(`{"method":"item/started","params":{"threadId":"main","turnId":"t","item":{"type":"subAgentActivity","id":"a1","kind":"started","agentThreadId":"child","agentPath":"/root/tidy_up","model":"m"}}}`))
	res := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"child","turnId":"c","item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"Now do it again"}]}}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "user_message" || res.Events[0].Item.ParentKey != "agent:child" || body(t, res.Events[0].Item.Body)["text"] != "Now do it again" {
		t.Fatalf("a message to a sub-agent: %+v", res.Events)
	}
	// Spoken to again, it is working again; when that turn ends, it is done again.
	if res = tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"c2","status":"inProgress"}}}`)); res.Events[0].Item.Status != session.ItemRunning || res.Events[0].Kind != session.EventItem {
		t.Fatalf("a sub-agent's second turn: %+v", res.Events)
	}
	if res = tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"c2","status":"completed"}}}`)); res.Events[0].Item.Status != session.ItemCompleted || tr.InTurn() {
		t.Fatalf("the end of a sub-agent's turn: %+v", res.Events)
	}
}

// A notification nobody has a mapping for is shown, once per kind, counting how often it came.
func TestAnUnknownNotificationIsShown(t *testing.T) {
	tr := NewTranslator()
	var seen []string
	tr.OnUnknown = func(where string, _ json.RawMessage) { seen = append(seen, where) }
	first := tr.Frame([]byte(`{"method":"something/new","params":{"secret":"s3","depth":3}}`))
	again := tr.Frame([]byte(`{"method":"something/new","params":{"secret":"s4","depth":4}}`))
	if len(first.Events) != 1 || len(again.Events) != 1 || first.Events[0].Item.Key != again.Events[0].Item.Key {
		t.Fatalf("an unknown notification twice: %+v %+v", first.Events, again.Events)
	}
	b := body(t, again.Events[0].Item.Body)
	if b["where"] != "notification something/new" || b["count"] != float64(2) || !strings.Contains(b["sample"].(string), `"depth":4`) || len(seen) != 2 {
		t.Fatalf("the card: %v (reported %v)", b, seen)
	}
}
