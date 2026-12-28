package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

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
	for _, name := range []string{"approve", "decline", "patch", "subagent", "image"} {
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

func TestAgentMessageQuestions(t *testing.T) {
	tr := NewTranslator()
	tr.SetThread("parent")
	tr.Frame([]byte(`{"method":"thread/started","params":{"thread":{"id":"child","parentThreadId":"parent"}}}`))
	frame := func(questions string) Result {
		return tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"child","item":{"type":"agentMessage","id":"q","delivery":"async","text":"I found two releases.\n\nWhich release?\n- Stable\n- Beta\n\nAnything else?","questions":` + questions + `}}}`))
	}
	res := frame(`[{"title":"Which release?","options":["Stable","Beta"]},{"title":"Anything else?"}]`)
	if len(res.Events) != 1 || res.Events[0].Request == nil || len(res.Replies) != 0 {
		t.Fatal(res)
	}
	r := res.Events[0].Request
	if r.ParentKey != "agent:child" || string(r.Detail) != `{"message":"I found two releases."}` || len(r.Questions) != 2 ||
		r.Questions[0].ID == r.Questions[1].ID || !r.Questions[1].FreeText || len(r.Questions[1].Options) != 0 {
		t.Fatalf("child question: %+v", r)
	}
	for _, questions := range []string{"null", "[]", `[{"options":["Stable"]}]`, `[{"title":"Which?","options":[{}]}]`} {
		res := frame(questions)
		if len(res.Events) != 1 || res.Events[0].Item == nil || res.Events[0].Item.Type != "assistant_message" {
			t.Fatalf("lost message with questions %s: %+v", questions, res)
		}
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
	if b["title"] != "Count to five" || b["result"] != "1, 2, 3, 4, 5" || b["model"] != "gpt-6-astra" || b["agentType"] != b["model"] {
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

// The app-server reports the thread's running total; a turn's usage is what that turn added.
func TestUsageIsPerTurn(t *testing.T) {
	ended := run(t, "approve").kinds(session.EventTurnEnded)
	if len(ended) != 2 || ended[0].Usage.Input != 32869 || ended[1].Usage.Input != 54647-32869 || ended[1].Usage.Output != 91-68 || ended[1].Usage.CacheRead != 32640-16256 {
		t.Fatalf("usage per turn: %+v, %+v", ended[0].Usage, ended[1].Usage)
	}
	// A resumed thread's first report already holds the turns before it.
	tr := NewTranslator()
	tr.SetThread("t")
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u3","status":"inProgress"}}}`))
	tr.Frame([]byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","turnId":"u3","tokenUsage":{"total":{"totalTokens":54738,"inputTokens":54647,"cachedInputTokens":32640,"outputTokens":91,"reasoningOutputTokens":14},"last":{"totalTokens":21801,"inputTokens":21778,"cachedInputTokens":16384,"outputTokens":23,"reasoningOutputTokens":14}}}}`))
	res := tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u3","status":"completed"}}}`))
	if u := res.Events[0].Usage; u == nil || u.Input != 21778 || u.Output != 23 || u.CacheRead != 16384 || u.Reasoning != 14 {
		t.Fatalf("a resumed thread's turn: %+v", u)
	}
}

// A sub-agent still working when the turn that started it ends is marked as working in the
// background, so settling that turn leaves it alone. Its own turn ending finishes it, and work it
// reports in between does not leave a turn open forever.
func TestASubAgentOutlivesItsTurn(t *testing.T) {
	tr := NewTranslator()
	tr.SetThread("main")
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"main","turn":{"id":"p1","status":"inProgress"}}}`))
	tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"main","turnId":"p1","item":{"type":"subAgentActivity","id":"a1","kind":"started","agentThreadId":"child","agentPath":"/root/long_job","model":"m"}}}`))
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"c1","status":"inProgress"}}}`))
	res := tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"main","turn":{"id":"p1","status":"completed"}}}`))
	if len(res.Events) != 2 || res.Events[0].Item == nil || res.Events[0].Item.Status != session.ItemRunning ||
		body(t, res.Events[0].Item.Body)["background"] != true || res.Events[1].Kind != session.EventTurnEnded {
		t.Fatalf("the parent's turn ending: %+v", res.Events)
	}
	// The child goes on: what it does is shown in its card.
	res = tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"child","turnId":"c1","item":{"type":"agentMessage","id":"m1","text":"still going"}}}`))
	if len(res.Events) != 1 || res.Events[0].Item.ParentKey != "agent:child" {
		t.Fatalf("the child's later work: %+v", res.Events)
	}
	res = tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"c1","status":"completed"}}}`))
	if len(res.Events) != 2 || res.Events[0].Item.Status != session.ItemCompleted || body(t, res.Events[0].Item.Body)["background"] != nil ||
		res.Events[1].Kind != session.EventTurnEnded || res.Events[1].Status != session.TurnCompleted {
		t.Fatalf("the child's turn ending: %+v", res.Events)
	}

	// While a turn of the parent's runs, a child's turn ending never ends it.
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"c2","status":"inProgress"}}}`))
	tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"child","turnId":"c2","item":{"type":"agentMessage","id":"m2","text":"again"}}}`))
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"main","turn":{"id":"p2","status":"inProgress"}}}`))
	res = tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"c2","status":"completed"}}}`))
	if len(res.Events) != 1 || res.Events[0].Kind != session.EventItem {
		t.Fatalf("a child's turn ending during the parent's: %+v", res.Events)
	}
	// And the process ending settles a sub-agent still at work.
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"c3","status":"inProgress"}}}`))
	if gone := tr.Gone(); len(gone) != 1 || gone[0].Item.Status != session.ItemInterrupted {
		t.Fatalf("at exit: %+v", gone)
	}
}

// An MCP form is put as questions, and the answers are sent back as the object it asked for.
func TestAnMCPForm(t *testing.T) {
	tr := NewTranslator()
	res := tr.Frame([]byte(`{"id":5,"method":"mcpServer/elicitation/request","params":{"serverName":"jira","threadId":"t","mode":"form","message":"New ticket",
		"requestedSchema":{"type":"object","required":["summary"],"properties":{
			"summary":{"type":"string","title":"Summary"},
			"points":{"type":"integer","description":"Story points"},
			"priority":{"type":"string","enum":["p1","p2"],"enumNames":["Urgent","Later"]},
			"notify":{"type":"boolean","title":"Notify"},
			"labels":{"type":"array","items":{"anyOf":[{"const":"bug","title":"Bug"},{"const":"ui","title":"UI"}]}}}}}}`))
	q := res.Events[0].Request
	var ids, opts []string
	for _, x := range q.Questions {
		ids = append(ids, x.ID)
		for _, o := range x.Options {
			opts = append(opts, o.Label)
		}
	}
	if strings.Join(ids, ",") != "summary,labels,notify,points,priority" || strings.Join(opts, ",") != "Bug,UI,Yes,No,Urgent,Later" || !q.Questions[1].Multi || !q.Questions[0].FreeText {
		t.Fatalf("the questions: %+v", q.Questions)
	}
	if len(q.Options) != 3 || q.Options[0].Decision != "accept" {
		t.Fatalf("the options: %+v", q.Options)
	}
	reply, _ := tr.Answer(q.Key, session.Answer{Decision: "accept", Answers: map[string][]string{
		"summary": {"It broke"}, "points": {"3"}, "priority": {"Urgent"}, "notify": {"No"}, "labels": {"Bug", "UI"}}})
	got, _ := json.Marshal(reply)
	if string(got) != `{"id":5,"result":{"_meta":null,"action":"accept","content":{"labels":["bug","ui"],"notify":false,"points":3,"priority":"p1","summary":"It broke"}}}` {
		t.Fatalf("the reply: %s", got)
	}
	// One this client cannot draw can only be refused: accepting it would send nothing.
	res = tr.Frame([]byte(`{"id":6,"method":"mcpServer/elicitation/request","params":{"serverName":"x","threadId":"t","mode":"form","message":"?",
		"requestedSchema":{"type":"object","properties":{"address":{"type":"object","properties":{"street":{"type":"string"}}}}}}}`))
	q = res.Events[0].Request
	if len(q.Options) != 2 || q.Options[0].Decision != "decline" || q.Options[1].Decision != "cancel" {
		t.Fatalf("an unmapped form's options: %+v", q.Options)
	}
	reply, _ = tr.Answer(q.Key, session.Answer{Decision: "accept"})
	if got, _ := json.Marshal(reply); string(got) != `{"id":6,"result":{"_meta":null,"action":"decline","content":null}}` {
		t.Fatalf("accepting an unmapped form: %s", got)
	}
}

// A form's questions say which fields may be left out, what each starts as and which must be a
// number, so a client can fill it in as the tool server asked; the defaults it shows are sent
// back as the values they stand for.
func TestAnMCPFormSaysWhatIsRequiredAndWhatItStartsAs(t *testing.T) {
	tr := NewTranslator()
	res := tr.Frame([]byte(`{"id":7,"method":"mcpServer/elicitation/request","params":{"serverName":"Deployer","threadId":"t","mode":"form","message":"Roll out",
		"requestedSchema":{"type":"object","required":["environment","replicas"],"properties":{
			"environment":{"type":"string","enum":["staging","production"],"enumNames":["Staging","Production"],"default":"production"},
			"replicas":{"type":"integer","description":"How many replicas?","default":2.0},
			"notify":{"type":"boolean","default":true},
			"regions":{"type":"array","items":{"type":"string","enum":["eu-west","us-east"]},"default":["us-east","nowhere"]},
			"weight":{"type":"number"},
			"big":{"type":"integer","default":9007199254740993},
			"exact":{"type":"integer","default":9007199254740993.0},
			"half":{"type":"integer","default":2.5},
			"tier":{"type":"string","oneOf":[{"const":"c1","title":"Small"},{"const":"c2","title":"Large"}],"default":"c9"},
			"note":{"type":"string","default":"first cut"},
			"zones":{"type":"array","items":{"type":"string","enum":["a","b"]},"default":[]}}}}}`))
	q := res.Events[0].Request
	got := map[string]session.Question{}
	var order []string
	for _, x := range q.Questions {
		got[x.ID] = x
		order = append(order, x.ID)
	}
	if strings.Join(order, ",") != "environment,replicas,big,exact,half,note,notify,regions,tier,weight,zones" {
		t.Fatalf("the order: %v", order)
	}
	for id, want := range map[string]struct {
		optional bool
		def      string
		input    string
	}{
		"environment": {false, "Production", ""},
		"replicas":    {false, "2", "integer"},
		"notify":      {true, "Yes", ""},
		"regions":     {true, "us-east", ""},
		"weight":      {true, "", "number"},
		"tier":        {true, "", ""}, // a default that is none of its choices is dropped
		"note":        {true, "first cut", ""},
		"zones":       {true, "", ""},
		"big":         {true, "9007199254740993", "integer"},
		"exact":       {true, "9007199254740993", "integer"},
		"half":        {true, "", "integer"},
	} {
		x := got[id]
		if x.Optional != want.optional || strings.Join(x.Default, ",") != want.def || x.Input != want.input {
			t.Errorf("%s: optional %v default %q input %q", id, x.Optional, x.Default, x.Input)
		}
	}
	// A default of none chosen is said, and no default is not.
	if zones, _ := json.Marshal(got["zones"]); !strings.Contains(string(zones), `"default":[]`) {
		t.Errorf("a default of none chosen: %s", zones)
	}
	if weight, _ := json.Marshal(got["weight"]); strings.Contains(string(weight), `"default"`) {
		t.Errorf("no default: %s", weight)
	}
	// What a client sends for the form as it was first shown.
	reply, _ := tr.Answer(q.Key, session.Answer{Decision: "accept", Answers: map[string][]string{
		"environment": {"Production"}, "replicas": {"2"}, "notify": {"Yes"}, "regions": {"us-east"}, "note": {"first cut"}}})
	raw, _ := json.Marshal(reply)
	if string(raw) != `{"id":7,"result":{"_meta":null,"action":"accept","content":{"environment":"production","note":"first cut","notify":true,"regions":["us-east"],"replicas":2}}}` {
		t.Fatalf("the reply: %s", raw)
	}
	// A choice of any number answered with none is sent as none, not left out.
	res = tr.Frame([]byte(`{"id":8,"method":"mcpServer/elicitation/request","params":{"serverName":"Deployer","threadId":"t","mode":"form","message":"Where?",
		"requestedSchema":{"type":"object","required":["regions"],"properties":{"regions":{"type":"array","items":{"type":"string","enum":["eu-west","us-east"]}}}}}}`))
	reply, _ = tr.Answer(res.Events[0].Request.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"regions": {}}})
	if raw, _ = json.Marshal(reply); string(raw) != `{"id":8,"result":{"_meta":null,"action":"accept","content":{"regions":[]}}}` {
		t.Fatalf("none chosen: %s", raw)
	}
}

// The buttons are exactly the decisions the app-server listed, and each sends the one it names.
func TestApprovalButtonsAreTheListedDecisions(t *testing.T) {
	ask := func(available string) (*Translator, *session.RequestOpen) {
		tr := NewTranslator()
		res := tr.Frame([]byte(`{"id":3,"method":"item/commandExecution/requestApproval","params":{"command":"make","cwd":"/w","availableDecisions":` + available + `}}`))
		return tr, res.Events[0].Request
	}
	options := func(q *session.RequestOpen) string {
		var out []string
		for _, o := range q.Options {
			out = append(out, o.Decision+":"+o.Label)
		}
		return strings.Join(out, ",")
	}
	reply := func(tr *Translator, q *session.RequestOpen, decision string) string {
		v, _ := tr.Answer(q.Key, session.Answer{Decision: decision})
		b, _ := json.Marshal(v.(map[string]any)["result"])
		return string(b)
	}
	tr, q := ask(`["accept","acceptForSession",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["make"]}},"decline"]`)
	if got := options(q); got != "accept:Allow,accept_session:Allow for this session,decline:Deny" {
		t.Fatalf("options: %s", got)
	}
	if got := reply(tr, q, "accept_session"); got != `{"decision":"acceptForSession"}` {
		t.Fatalf("allow for this session sent %s", got)
	}
	// Nothing to allow with: no Allow button, and an accept that was not offered is a refusal.
	tr, q = ask(`["acceptForSession","decline"]`)
	if got := options(q); got != "accept_session:Allow for this session,decline:Deny" {
		t.Fatalf("options: %s", got)
	}
	if got := reply(tr, q, "accept"); got != `{"decision":"decline"}` {
		t.Fatalf("an accept not offered sent %s", got)
	}
	// Only a rule beyond the session on offer: that is what the button says and sends.
	tr, q = ask(`["accept",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["make"]}},"cancel"]`)
	if got := options(q); got != "accept:Allow,accept_session:Always allow this command,cancel:Deny and stop" {
		t.Fatalf("options: %s", got)
	}
	if got := reply(tr, q, "accept_session"); got != `{"decision":{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["make"]}}}` {
		t.Fatalf("always allow sent %s", got)
	}
}

// Shapes this code does not know are shown, not dropped: an item whose fields have another
// shape, a child thread's unknown notification, and a malformed last line.
func TestUnknownShapesAreNeverDropped(t *testing.T) {
	tr := NewTranslator()
	tr.SetThread("main")
	var seen []string
	tr.OnUnknown = func(where string, _ json.RawMessage) { seen = append(seen, where) }
	res := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"main","item":{"type":"reasoning","id":"r1","summary":[],"content":[{"type":"reasoning_text","text":"Weighing it up"}]}}}`))
	if len(res.Events) != 1 || body(t, res.Events[0].Item.Body)["text"] != "Weighing it up" {
		t.Fatalf("reasoning in parts: %+v", res.Events)
	}
	res = tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"main","item":{"type":"agentMessage","id":"x1","text":{"rich":true}}}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "tool" || res.Events[0].Item.Key != "x1" {
		t.Fatalf("an item of another shape: %+v", res.Events)
	}
	started := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"main","item":{"type":"subAgentActivity","id":"a1","kind":"started","agentThreadId":"child","agentPath":"/root/x"}}}`))
	card := ""
	for _, e := range started.Events {
		if e.Item != nil && e.Item.Type == "subagent" {
			card = e.Item.Key
		}
	}
	// A child's unknown notification goes under its card, counted apart from the main thread's.
	res = tr.Frame([]byte(`{"method":"child/novelty","params":{"threadId":"child","depth":2}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "unknown" || card == "" || res.Events[0].Item.ParentKey != card {
		t.Fatalf("a child's unknown notification: %+v (card %q)", res.Events, card)
	}
	top := tr.Frame([]byte(`{"method":"child/novelty","params":{"threadId":"main","depth":1}}`))
	if len(top.Events) != 1 || top.Events[0].Item.ParentKey != "" || top.Events[0].Item.Key == res.Events[0].Item.Key || body(t, top.Events[0].Item.Body)["count"] != float64(1) {
		t.Fatalf("the main thread's same notification: %+v", top.Events)
	}
	// So does a request from the child that this client cannot answer.
	req := tr.Frame([]byte(`{"id":7,"method":"child/ask","params":{"threadId":"child"}}`))
	if len(req.Events) != 1 || req.Events[0].Item.Type != "unknown" || req.Events[0].Item.ParentKey != card || len(req.Replies) != 1 {
		t.Fatalf("a child's unsupported request: %+v", req)
	}
	// And an item from the child that cannot be read at all.
	bad := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"child","item":{"type":"agentMessage","id":5}}}`))
	if len(bad.Events) != 1 || bad.Events[0].Item.Type != "unknown" || bad.Events[0].Item.ParentKey != card {
		t.Fatalf("a child's undecodable item: %+v", bad.Events)
	}
	res = tr.Frame([]byte(`{"method":"turn/compl`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "unknown" {
		t.Fatalf("a malformed line: %+v", res.Events)
	}
	if strings.Join(seen, ",") != "item agentMessage,notification child/novelty,notification child/novelty,request child/ask,undecodable item,not json" {
		t.Fatalf("reported: %v", seen)
	}
}

// A quota failure says when it frees up: from the message, or else from the account's limits.
func TestAUsageLimitSaysWhenItResets(t *testing.T) {
	now := time.Date(2026, 11, 30, 16, 0, 0, 0, time.Local)
	for msg, want := range map[string]time.Time{
		"You've hit your usage limit. Upgrade to Pro (https://chatgpt.com/explore/pro), visit https://chatgpt.com/settings/usage to purchase more credits or try again at 5:30 PM.": time.Date(2026, 11, 30, 17, 30, 0, 0, time.Local),
		"You've hit your usage limit. Try again at 9:05 AM.":               time.Date(2026, 12, 1, 9, 5, 0, 0, time.Local),
		"You've hit your usage limit. Try again at Dec 3rd, 2026 4:05 PM.": time.Date(2026, 12, 3, 16, 5, 0, 0, time.Local),
		"Rate limited; try again in 2 hours 5 minutes.":                    now.Add(2*time.Hour + 5*time.Minute),
	} {
		if got, ok := retryAt(msg, now); !ok || !got.Equal(want) {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
	}
	tr := NewTranslator()
	tr.SetThread("t")
	tr.Frame([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1796079836},"secondary":{"usedPercent":40,"resetsAt":1796579836}}}}`))
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u","status":"inProgress"}}}`))
	res := tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded"}}}}`))
	if f := res.Events[0].Failure; f == nil || f.Class != "usage_limit" || f.ResetAt == nil || f.ResetAt.Unix() != 1796079836 {
		t.Fatalf("the failure: %+v", f)
	}
}

// A compaction's row is working while Codex summarises, and done when it has.
func TestACompactionShowsWhileItRuns(t *testing.T) {
	tr := NewTranslator()
	tr.Frame([]byte(`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u","status":"inProgress"}}}`))
	for _, c := range []struct{ method, completed, want string }{{"item/started", "null", session.ItemRunning}, {"item/completed", "2", session.ItemCompleted}} {
		res := tr.Frame([]byte(`{"method":"` + c.method + `","params":{"threadId":"t","turnId":"u","item":{"type":"contextCompaction","id":"c1","startedAtMs":1,"completedAtMs":` + c.completed + `}}}`))
		if len(res.Events) != 1 || res.Events[0].Item == nil || res.Events[0].Item.Key != "c1" || res.Events[0].Item.Type != "compaction" || res.Events[0].Item.Status != c.want {
			t.Fatalf("%s: %+v", c.method, res.Events)
		}
	}
}

func TestChildTotalsCountDistinctTurnsAndTools(t *testing.T) {
	tr := NewTranslator()
	tr.SetThread("parent")
	tr.Frame([]byte(`{"method":"item/started","params":{"threadId":"parent","item":{"type":"subAgentActivity","kind":"started","agentThreadId":"child","agentPath":"/root/explore","id":"spawn"}}}`))
	for _, f := range []string{
		`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"a"}}}`,
		`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"a"}}}`,
		`{"method":"item/started","params":{"threadId":"child","item":{"type":"commandExecution","id":"cmd","command":"ls"}}}`,
		`{"method":"item/completed","params":{"threadId":"child","item":{"type":"commandExecution","id":"cmd","command":"ls"}}}`,
		`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"a","status":"completed"}}}`,
		`{"method":"turn/started","params":{"threadId":"child","turn":{"id":"b"}}}`,
		`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"a","status":"completed"}}}`,
	} {
		tr.Frame([]byte(f))
	}
	ag := tr.agents["child"]
	if ag.activeTurn != "b" || ag.status != session.ItemRunning {
		t.Fatalf("late completion settled the new turn: %+v", ag)
	}
	frame := tr.Frame([]byte(`{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"b","status":"completed"}}}`))
	card := body(t, frame.Events[0].Item.Body)
	if card["toolCount"] != float64(1) || card["turnCount"] != float64(2) {
		t.Fatalf("final counts: %v", card)
	}
}

// A generated image, recorded (its data cut down to a small picture): a running step, then
// the picture as the file Codex saved, with the prompt it was made from. Its data is never in
// the item.
func TestAGeneratedImage(t *testing.T) {
	r := run(t, "image")
	var seen []session.ItemUpdate
	for _, e := range r.kinds(session.EventItem) {
		if e.Item.Type == "image_generation" {
			seen = append(seen, *e.Item)
		}
		if strings.Contains(string(e.Item.Body), "iVBORw0KGgo") {
			t.Fatalf("image data in a %s item", e.Item.Type)
		}
	}
	if len(seen) != 2 || seen[0].Status != session.ItemRunning || seen[1].Status != session.ItemCompleted || seen[0].Key != seen[1].Key {
		t.Fatalf("image items: %+v", seen)
	}
	if b := body(t, seen[0].Body); b["path"] != nil || b["revisedPrompt"] != nil || b["failure"] != nil {
		t.Fatalf("while it runs: %v", b)
	}
	b := body(t, seen[1].Body)
	if b["path"] != "/home/user/.codex/generated_images/01a24000-10f9-7000-92d0-8c720368882e/exec-60481b2e-cf78-4409-b101-239f75575a0e.png" {
		t.Fatalf("the image's path: %v", b["path"])
	}
	if p, _ := b["revisedPrompt"].(string); !strings.HasPrefix(p, "Create a small, simple logo") || b["failure"] != nil {
		t.Fatalf("the completed image: %v", b)
	}
}

// The two outlines the shape flywheel reported (issue #129), with no savedPath: the item still
// decodes, and the image's data is written to a file rather than carried in the item.
func TestAGeneratedImageCodexDidNotSave(t *testing.T) {
	dir := t.TempDir()
	tr := NewTranslator()
	tr.SetThread("th")
	tr.ImageDir = dir
	var unknown []string
	tr.OnUnknown = func(where string, _ json.RawMessage) { unknown = append(unknown, where) }
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYPj/HwAEAQH/2jL1fgAAAABJRU5ErkJggg=="
	item := func(status, result, revised, completedAt string) []byte {
		return []byte(`{"method":"item/` + map[string]string{"inProgress": "started", "completed": "completed"}[status] + `","params":{"threadId":"th","item":{"id":"ig_1","type":"imageGeneration","status":"` + status + `","result":"` + result + `","revisedPrompt":` + revised + `,"startedAtMs":1796370083145,"completedAtMs":` + completedAt + `,"generationId":null,"failure":null,"transparentBackground":null}}}`)
	}
	running := tr.Frame(item("inProgress", "", "null", "null"))
	if len(running.Events) != 1 || running.Events[0].Item.Type != "image_generation" || running.Events[0].Item.Status != session.ItemRunning {
		t.Fatalf("running: %+v", running.Events)
	}
	if b := body(t, running.Events[0].Item.Body); b["path"] != nil || b["revisedPrompt"] != nil {
		t.Fatalf("running: %v", b)
	}
	done := tr.Frame(item("completed", png, `"A sage-green flywheel"`, "1796370094424"))
	if len(done.Events) != 1 || done.Events[0].Item.Status != session.ItemCompleted {
		t.Fatalf("completed: %+v", done.Events)
	}
	b := body(t, done.Events[0].Item.Body)
	want := filepath.Join(dir, "th", "ig_1.png")
	if b["path"] != want || b["revisedPrompt"] != "A sage-green flywheel" || b["failure"] != nil {
		t.Fatalf("completed: %v", b)
	}
	if strings.Contains(string(done.Events[0].Item.Body), png) {
		t.Fatal("the image's data is in the item")
	}
	if got, err := os.ReadFile(want); err != nil || !strings.HasPrefix(string(got), "\x89PNG") {
		t.Fatalf("the written image: %v", err)
	}
	if len(unknown) != 0 {
		t.Fatalf("reported as unknown: %v", unknown)
	}
}

// An image that was not generated says why, and shows no picture.
func TestAGeneratedImageThatFailed(t *testing.T) {
	tr := NewTranslator()
	tr.ImageDir = t.TempDir()
	res := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"th","item":{"id":"ig_2","type":"imageGeneration","status":"failed","result":"","revisedPrompt":null,"failure":{"type":"usageLimitExceeded","limitId":"images","resetsAt":1796379836}}}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Status != session.ItemFailed {
		t.Fatalf("failed: %+v", res.Events)
	}
	b := body(t, res.Events[0].Item.Body)
	if f, _ := b["failure"].(string); !strings.HasPrefix(f, "The image generation limit was reached. It resets at ") || b["path"] != nil {
		t.Fatalf("failed: %v", b)
	}
}

// An MCP tool call's result is still read as one: its text, and the server's icon from _meta.
func TestAnMCPToolCallResult(t *testing.T) {
	tr := NewTranslator()
	var unknown []string
	tr.OnUnknown = func(where string, _ json.RawMessage) { unknown = append(unknown, where) }
	res := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"th","item":{"id":"m1","type":"mcpToolCall","status":"completed","server":"docs","tool":"search","arguments":{"q":"x"},"result":{"content":[{"type":"text","text":"found it"}],"structuredContent":null,"_meta":null},"error":null}}}`))
	if len(res.Events) != 1 || res.Events[0].Item.Type != "tool" || res.Events[0].Item.Status != session.ItemCompleted {
		t.Fatalf("mcp: %+v", res.Events)
	}
	if b := body(t, res.Events[0].Item.Body); b["output"] != "found it" || b["name"] != "mcp__docs__search" || b["isError"] != false {
		t.Fatalf("mcp: %v", b)
	}
	res = tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"th","item":{"id":"m2","type":"mcpToolCall","status":"completed","server":"docs","tool":"search","arguments":{},"result":{"content":[],"structuredContent":{"n":1}}}}}`))
	if b := body(t, res.Events[0].Item.Body); b["output"] != `{"n":1}` {
		t.Fatalf("structured: %v", b)
	}
	if len(unknown) != 0 {
		t.Fatalf("reported as unknown: %v", unknown)
	}
}

// An MCP App's view, as codex-cli 0.177.4 passes its result on (the embedded resource as it
// was), rides on the tool's body as "app", only once the call completed without error.
func TestAnMCPAppViewRidesOnItsCall(t *testing.T) {
	tr := NewTranslator()
	item := `{"method":"item/%s","params":{"threadId":"th","item":{"id":"a%d","type":"mcpToolCall","status":"%s","server":"probe","tool":"show_chart","arguments":{},"result":{"content":[{"type":"text","text":"Chart shown."},{"type":"resource","resource":{"uri":"ui://probe/chart","mimeType":"text/html;profile=mcp-app","text":"<h1>Hi</h1>","_meta":{"ui":{"prefersBorder":true}}}}],"structuredContent":{"points":[1,2,3]},"_meta":{"ui":{"resourceUri":"ui://probe/chart"}}},"error":%s}}}`
	res := tr.Frame(fmt.Appendf(nil, item, "completed", 1, "completed", "null"))
	b := body(t, res.Events[0].Item.Body)
	app, _ := b["app"].(map[string]any)
	if out, _ := b["output"].(string); !strings.HasPrefix(out, "Chart shown.") || app["uri"] != "ui://probe/chart" || app["html"] != "<h1>Hi</h1>" || app["prefersBorder"] != true || fmt.Sprint(app["structuredContent"]) != "map[points:[1 2 3]]" {
		t.Fatalf("app: %v", b)
	}
	res = tr.Frame(fmt.Appendf(nil, item, "completed", 2, "failed", `{"message":"no"}`))
	if b := body(t, res.Events[0].Item.Body); b["app"] != nil {
		t.Fatalf("a failed call's view: %v", b["app"])
	}
	res = tr.Frame(fmt.Appendf(nil, item, "started", 3, "inProgress", "null"))
	if b := body(t, res.Events[0].Item.Body); b["app"] != nil {
		t.Fatalf("a running call's view: %v", b["app"])
	}
}

// An item this code cannot read is shown with its long strings cut short, not dumped whole.
func TestAnUnreadableItemIsClipped(t *testing.T) {
	tr := NewTranslator()
	tr.OnUnknown = func(string, json.RawMessage) {}
	big := strings.Repeat("A", 100000)
	res := tr.Frame([]byte(`{"method":"item/completed","params":{"threadId":"th","item":{"id":"n1","type":"novelThing","payload":"` + big + `"}}}`))
	if len(res.Events) != 1 || len(res.Events[0].Item.Body) > 5000 || !strings.Contains(string(res.Events[0].Item.Body), "(100000 bytes)") {
		t.Fatalf("clipped: %d bytes", len(res.Events[0].Item.Body))
	}
}
