package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// questionsBackend is an account with machines that each answer the question methods from a
// function.
type questionsBackend struct {
	senderStub
	access Access
	hosts  []Host
	answer map[string]func(method string, params, result any) error
}

func (b questionsBackend) Access(context.Context, Caller) (Access, error) { return b.access, nil }
func (b questionsBackend) Hosts(context.Context, Caller) ([]Host, error)  { return b.hosts, nil }
func (b questionsBackend) Dial(_ context.Context, _ Caller, h Host) (Conn, string, error) {
	if b.answer[h.ID] == nil {
		return nil, AccessOffline, nil
	}
	return questionsConn(b.answer[h.ID]), AccessGranted, nil
}

type questionsConn func(method string, params, result any) error

func (c questionsConn) Call(_ context.Context, method string, params, result any) error {
	return c(method, params, result)
}
func (questionsConn) Close() {}

var inboxOn = Access{Enabled: true, Steer: true, Inbox: true}

// callTool calls a tool through the MCP SDK, which checks the answer against its output schema.
func callTool(t *testing.T, tools *Tools, place Place, name string, args any) (string, error) {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := tools.Server(place, nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return "", errors.New(text)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	return string(raw), nil
}

// question_ask sends what the agent wrote to its own machine, which tells the asking session
// from the calling process: the tool never names a session.
func TestQuestionAskFilesOnTheCallersOwnMachine(t *testing.T) {
	var got wire.QuestionsAskParams
	b := questionsBackend{access: inboxOn, hosts: []Host{{ID: "m1", Name: "build-box", Online: true}, {ID: "m2", Name: "studio-mac", Online: true}},
		answer: map[string]func(string, any, any) error{
			"m1": func(method string, params, result any) error {
				if method != wire.MethodQuestionsAsk {
					return errUnsupported
				}
				got = params.(wire.QuestionsAskParams)
				*result.(*wire.QuestionsAskResult) = wire.QuestionsAskResult{ID: "qst_1", Key: got.Key, State: wire.QuestionStateOpen, Revision: 1, Created: true}
				return nil
			},
			"m2": func(string, any, any) error { return errors.New("asked the wrong machine") },
		}}
	tools := New(b, "https://outpost.example", "test", LocalName)
	args := map[string]any{"key": "evals-4bit", "title": "Move nightly evals to the 4-bit build?", "resume": "If switch: flip the job.",
		"options":     []map[string]any{{"id": "switch", "label": "Switch tonight", "description": "Keep the old build."}, {"id": "stay", "label": "Stay on 8-bit"}},
		"recommended": "switch", "alert": "none", "supersedes": []string{"old-key"}}

	// A caller outpost-local could not link to a session files nothing.
	if _, err := callTool(t, tools, Device, "question_ask", args); err == nil || got.Key != "" {
		t.Fatalf("an unlinked caller filed a question: %v", err)
	}
	tools.LocalTarget = func() (string, string, bool) { return "m1", "ses_a", true }
	out, err := callTool(t, tools, Device, "question_ask", args)
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "evals-4bit" || len(got.Options) != 2 || wire.Val(got.Options[0].Description, "") != "Keep the old build." || got.Options[1].Description != nil ||
		wire.Val(got.Recommended, "") != "switch" || wire.Val(got.Resume, "") == "" || wire.Val(got.Alert, "") != "none" || got.Body != nil ||
		got.Message != nil || got.FreeText != nil || len(got.Supersedes) != 1 || got.Questions != nil {
		t.Fatalf("sent to the machine: %+v", got)
	}
	if !strings.Contains(out, `"id":"qst_1"`) || !strings.Contains(out, `"created":true`) || !strings.Contains(out, "Do not wait for it") {
		t.Fatalf("answer: %s", out)
	}

	// Several questions on one card go as questions.
	got = wire.QuestionsAskParams{}
	multi := map[string]any{"key": "evals", "title": "The nightly evals", "questions": []map[string]any{
		{"id": "build", "header": "Build", "text": "Which build?", "options": []map[string]any{{"id": "a", "label": "A"}, {"id": "b", "label": "B"}}, "freeText": false},
		{"id": "old", "header": "Old build", "text": "Keep it?", "options": []map[string]any{{"id": "y", "label": "Yes"}, {"id": "n", "label": "No"}}},
	}}
	if _, err := callTool(t, tools, Device, "question_ask", multi); err != nil {
		t.Fatal(err)
	}
	if len(got.Questions) != 2 || got.Options != nil || got.Questions[0].FreeText == nil || *got.Questions[0].FreeText || got.Questions[1].FreeText != nil {
		t.Fatalf("a card of several: %+v", got)
	}

	// With the account's Inbox off the tools say where to turn it on, and ask no machine.
	got = wire.QuestionsAskParams{}
	b.access.Inbox = false
	off := New(b, "https://outpost.example", "test", LocalName)
	off.LocalTarget = tools.LocalTarget
	for name, args := range map[string]map[string]any{
		"question_ask": {"key": "k", "title": "t"}, "question_withdraw": {"key": "k"}, "questions_list": {}, "question_read": {"machine": "m1", "id": "qst_1"},
	} {
		_, err := callTool(t, off, Device, name, args)
		if err == nil || !strings.Contains(err.Error(), "Inbox is not turned on") || !strings.Contains(err.Error(), "/preferences#labs") {
			t.Fatalf("%s with Inbox off: %v", name, err)
		}
	}
	if got.Key != "" {
		t.Fatal("a machine was asked with Inbox off")
	}
}

func TestQuestionWithdrawNeedsAnIDOrAKey(t *testing.T) {
	var got wire.QuestionsWithdrawParams
	b := questionsBackend{access: inboxOn, hosts: []Host{{ID: "m1", Name: "build-box", Online: true}},
		answer: map[string]func(string, any, any) error{"m1": func(method string, params, result any) error {
			got = params.(wire.QuestionsWithdrawParams)
			*result.(*wire.QuestionsAskResult) = wire.QuestionsAskResult{ID: "qst_1", Key: "cert", State: wire.QuestionStateWithdrawn, Revision: 2}
			return nil
		}}}
	tools := New(b, "", "test", LocalName)
	tools.LocalTarget = func() (string, string, bool) { return "m1", "ses_a", true }
	if _, err := callTool(t, tools, Device, "question_withdraw", map[string]any{}); err == nil {
		t.Fatal("withdrew without an id or a key")
	}
	out, err := callTool(t, tools, Device, "question_withdraw", map[string]any{"key": "cert"})
	if err != nil || wire.Val(got.Key, "") != "cert" || got.ID != nil || !strings.Contains(out, `"state":"withdrawn"`) {
		t.Fatalf("withdraw: %s, %v, sent %+v", out, err, got)
	}
}

// questions_list asks every machine, newest asked first, and says which it could not ask.
func TestQuestionsListAsksEveryMachine(t *testing.T) {
	// The machines are asked at once: each on its own goroutine.
	var mu sync.Mutex
	var asked []string
	rows := func(js string) func(string, any, any) error {
		return func(method string, params, result any) error {
			if method != wire.MethodQuestionsList {
				return errUnsupported
			}
			mu.Lock()
			asked = append(asked, wire.Val(params.(wire.QuestionsListParams).State, ""))
			mu.Unlock()
			return json.Unmarshal([]byte(js), result)
		}
	}
	b := questionsBackend{access: Access{Enabled: true, Inbox: true}, hosts: []Host{
		{ID: "m1", Name: "build-box", Online: true}, {ID: "m2", Name: "studio-mac", Online: true}, {ID: "m3", Name: "old-box", Online: true}, {ID: "m4", Name: "away", Online: false}},
		answer: map[string]func(string, any, any) error{
			"m1": rows(`{"questions":[{"id":"qst_1","sessionId":"ses_a","agentName":"LLMOps","key":"evals","revision":2,"state":"open","title":"Move the evals?",
				"options":[{"id":"switch","label":"Switch","description":"Tonight"},{"id":"stay","label":"Stay"}],"recommended":"switch","freeText":true,
				"askedAt":"2026-12-16T09:00:00Z","updatedAt":"2026-12-17T09:00:00Z"}]}`),
			"m2": rows(`{"questions":[{"id":"qst_2","sessionId":"ses_b","agentName":"SRE","key":"cert","revision":1,"state":"open","title":"Two things",
				"options":[],"freeText":true,"questions":[{"id":"a","header":"A","text":"A?","options":[{"id":"y","label":"Yes"},{"id":"n","label":"No"}],"freeText":false},
				{"id":"b","header":"B","text":"B?","options":[{"id":"y","label":"Yes"},{"id":"n","label":"No"}]}],
				"askedAt":"2026-12-18T09:00:00Z","updatedAt":"2026-12-18T09:00:00Z"}]}`),
			"m3": func(string, any, any) error {
				return &wire.Error{Code: wire.CodeMethodNotFound, Message: "method not found"}
			},
		}}
	// Reading needs only Allow MCP, not steering, on the public server too.
	out, err := callTool(t, New(b, "", "test", ""), Public, "questions_list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var got Questions
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Questions) != 2 || got.Questions[0].ID != "qst_2" || got.Questions[0].Machine != "studio-mac" || got.Questions[0].Agent != "SRE" ||
		len(got.Questions[0].Questions) != 2 || got.Questions[0].Questions[0].FreeText == nil || got.Questions[0].Questions[1].FreeText != nil {
		t.Fatalf("rows: %+v", got.Questions)
	}
	if q := got.Questions[1]; q.MachineID != "m1" || q.Session != "ses_a" || q.Revision != 2 || q.Recommended != "switch" || len(q.Options) != 2 ||
		q.Options[0].Description != "Tonight" || q.Body != "" || q.AskedAt.IsZero() || q.ClosedAt != nil {
		t.Fatalf("row: %+v", q)
	}
	if len(got.Skipped) != 2 || got.Skipped[0].Name != "old-box" || !strings.Contains(got.Skipped[0].Error, "too old to keep questions") ||
		got.Skipped[1].Name != "away" || got.Skipped[1].Access != AccessOffline {
		t.Fatalf("skipped: %+v", got.Skipped)
	}
	if len(asked) != 2 || asked[0] != "open" || asked[1] != "open" {
		t.Fatalf("asked for: %v", asked)
	}
	if _, err := callTool(t, New(b, "", "test", ""), Public, "questions_list", map[string]any{"state": "closed"}); err == nil {
		t.Fatal("an unknown state was taken")
	}
	// With MCP off for the account, nothing is read.
	b.access.Enabled = false
	if _, err := callTool(t, New(b, "", "test", ""), Public, "questions_list", map[string]any{}); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("MCP off: %v", err)
	}
}

func TestQuestionReadGivesTheWholeQuestion(t *testing.T) {
	b := questionsBackend{access: inboxOn, hosts: []Host{{ID: "m1", Name: "build-box", Online: true}},
		answer: map[string]func(string, any, any) error{"m1": func(method string, params, result any) error {
			if method != wire.MethodQuestionsRead {
				return errUnsupported
			}
			if params.(wire.QuestionsReadParams).ID != "qst_1" {
				return &wire.Error{Code: wire.CodeNotFound, Message: "no such question"}
			}
			return json.Unmarshal([]byte(`{"id":"qst_1","sessionId":"ses_a","agentName":"LLMOps","key":"evals","revision":1,"state":"withdrawn","title":"Move the evals?",
				"body":"Three nights are in.","resume":"If switch: flip the job.","options":[{"id":"switch","label":"Switch"},{"id":"stay","label":"Stay"}],"freeText":false,
				"askedAt":"2026-12-16T09:00:00Z","updatedAt":"2026-12-17T09:00:00Z","closedAt":"2026-12-17T09:00:00Z",
				"history":[{"seq":1,"at":"2026-12-16T09:00:00Z","type":"filed","actorKind":"agent","actorId":"ses_a","actorName":"LLMOps"},
				{"seq":2,"at":"2026-12-17T09:00:00Z","type":"withdrawn","actorKind":"agent","actorId":"ses_a"}]}`), result)
		}}}
	tools := New(b, "", "test", LocalName)
	out, err := callTool(t, tools, Device, "question_read", map[string]any{"machine": "build-box", "id": "qst_1"})
	if err != nil {
		t.Fatal(err)
	}
	var got Question
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Body != "Three nights are in." || got.Resume != "If switch: flip the job." || got.State != "withdrawn" || got.ClosedAt == nil ||
		len(got.History) != 2 || got.History[1].Type != "withdrawn" || got.FreeText {
		t.Fatalf("read: %+v", got)
	}
	if _, err := callTool(t, tools, Device, "question_read", map[string]any{"machine": "build-box", "id": "qst_none"}); err == nil || !strings.Contains(err.Error(), "no such question") {
		t.Fatalf("no such question: %v", err)
	}
}

// A question the person handed to an agent names that agent, and tells it when it is the one.
func TestQuestionReadShowsWhoItWasHandedTo(t *testing.T) {
	b := questionsBackend{access: inboxOn, hosts: []Host{{ID: "m1", Name: "build-box", Online: true}},
		answer: map[string]func(string, any, any) error{"m1": func(method string, params, result any) error {
			if method != wire.MethodQuestionsRead {
				return errUnsupported
			}
			return json.Unmarshal([]byte(`{"id":"qst_1","sessionId":"ses_a","agentName":"LLMOps","key":"evals","revision":1,"state":"open","title":"Move the evals?",
				"options":[{"id":"switch","label":"Switch"},{"id":"stay","label":"Stay"}],"freeText":false,"askedAt":"2026-12-16T09:00:00Z","updatedAt":"2026-12-17T09:00:00Z",
				"delegate":{"hostId":"m2","sessionId":"ses_scout","name":"Scout","at":"2026-12-17T09:00:00Z"}}`), result)
		}}}
	read := func(tools *Tools) *QuestionHandedTo {
		t.Helper()
		out, err := callTool(t, tools, Device, "question_read", map[string]any{"machine": "build-box", "id": "qst_1"})
		if err != nil {
			t.Fatal(err)
		}
		var got Question
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		return got.HandedTo
	}
	for name, c := range map[string]struct {
		machine, session string
		you              bool
	}{
		"the agent itself":               {"m2", "ses_scout", true},
		"another agent on its machine":   {"m2", "ses_other", false},
		"its session id on another host": {"m1", "ses_scout", false},
	} {
		tools := New(b, "", "test", LocalName)
		tools.LocalTarget = func() (string, string, bool) { return c.machine, c.session, true }
		if got := read(tools); got == nil || got.MachineID != "m2" || got.Session != "ses_scout" || got.Name != "Scout" || got.You != c.you {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	// A caller that is no session on a machine is never the agent.
	if got := read(New(b, "", "test", LocalName)); got == nil || got.You {
		t.Fatalf("with no session: %+v", got)
	}
}

// Filing and withdrawing are a named agent's own, so only the on-device server carries them.
func TestOnlyTheDeviceServerFilesQuestions(t *testing.T) {
	public, device := listed(t, Public), listed(t, Device)
	for _, name := range QuestionTools {
		onPublic := name == "questions_list" || name == "question_read" || name == "question_answer"
		if got := strings.Contains(" "+strings.Join(public, " ")+" ", " "+name+" "); got != onPublic {
			t.Errorf("%s on the public server: %t, want %t", name, got, onPublic)
		}
		if !strings.Contains(" "+strings.Join(device, " ")+" ", " "+name+" ") {
			t.Errorf("%s is missing from the device server", name)
		}
	}
}

// question_answer reads the question for its session, sends the answer as a command on it,
// and answers with the question as the machine then keeps it.
func TestQuestionAnswerSendsACommandOnTheAskersSession(t *testing.T) {
	var sent []wire.Command
	state, steer := "open", true
	machine := func(method string, params, result any) error {
		switch method {
		case wire.MethodQuestionsRead:
			js := `{"id":"qst_1","sessionId":"ses_a","agentName":"LLMOps","key":"evals","revision":2,"state":"` + state + `","title":"Move the evals?",
				"options":[{"id":"switch","label":"Switch"},{"id":"stay","label":"Stay"}],"freeText":true,"askedAt":"2026-12-16T09:00:00Z","updatedAt":"2026-12-17T09:00:00Z"`
			if state != "open" {
				js += `,"closedAt":"2026-12-18T09:00:00Z","resolution":{"option":{"id":"switch","label":"Switch"},"text":"Tonight.","by":"delegate","via":"Outpost MCP","at":"2026-12-18T09:00:00Z"}`
			}
			return json.Unmarshal([]byte(js+"}"), result)
		case wire.MethodCommand:
			if !steer {
				return &wire.Error{Code: 403, Message: `command needs the "steer" scope`}
			}
			sent = append(sent, params.(wire.Command))
			state = "answered"
			return nil
		}
		return errUnsupported
	}
	b := questionsBackend{access: inboxOn, hosts: []Host{{ID: "m1", Name: "build-box", Online: true}},
		answer: map[string]func(string, any, any) error{"m1": machine}}
	tools := New(b, "https://outpost.example", "test", "")
	args := map[string]any{"machine": "build-box", "id": "qst_1", "revision": 2, "option": "switch", "text": "Tonight."}

	for name, bad := range map[string]map[string]any{
		"no revision":        {"machine": "build-box", "id": "qst_1", "option": "switch"},
		"an unknown action":  {"machine": "build-box", "id": "qst_1", "revision": 2, "action": "approve"},
		"a time to answer":   {"machine": "build-box", "id": "qst_1", "revision": 2, "option": "switch", "until": "2026-12-20T09:00:00Z"},
		"a time that is not": {"machine": "build-box", "id": "qst_1", "action": "snooze", "until": "tomorrow"},
		"no id":              {"machine": "build-box", "id": " ", "revision": 2},
	} {
		if _, err := callTool(t, tools, Public, "question_answer", bad); err == nil || len(sent) != 0 {
			t.Fatalf("%s: %v, sent %d", name, err, len(sent))
		}
	}
	out, err := callTool(t, tools, Public, "question_answer", args)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if len(sent) != 1 || wire.Val(sent[0].SessionID, "") != "ses_a" || sent[0].Op != "question.answer" || json.Unmarshal(sent[0].Args, &got) != nil ||
		got["questionId"] != "qst_1" || got["revision"] != float64(2) || got["option"] != "switch" || got["text"] != "Tonight." || got["answers"] != nil {
		t.Fatalf("sent: %+v %s", sent, sent[0].Args)
	}
	if !strings.Contains(out, `"state":"answered"`) || !strings.Contains(out, `"by":"delegate"`) || !strings.Contains(out, `"via":"Outpost MCP"`) {
		t.Fatalf("answer: %s", out)
	}

	// Dropping needs no revision; a card of several sends one answer each.
	sent, state = nil, "open"
	if _, err := callTool(t, tools, Public, "question_answer", map[string]any{"machine": "m1", "id": "qst_1", "action": "drop"}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Op != "question.drop" || string(sent[0].Args) != `{"questionId":"qst_1"}` {
		t.Fatalf("drop sent: %+v %s", sent, sent[0].Args)
	}
	sent, state = nil, "open"
	if _, err := callTool(t, tools, Public, "question_answer", map[string]any{"machine": "m1", "id": "qst_1", "revision": 2,
		"answers": []map[string]any{{"id": "a", "option": "y"}, {"id": "b", "text": "Later"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sent[0].Args), `"answers":[{"id":"a","option":"y"},{"id":"b","text":"Later"}]`) {
		t.Fatalf("answers sent: %s", sent[0].Args)
	}

	// A snooze sends the time; without one it brings a snoozed question back.
	sent, state = nil, "open"
	if _, err := callTool(t, tools, Public, "question_answer", map[string]any{"machine": "m1", "id": "qst_1", "action": "snooze", "until": "2026-12-20T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Op != "question.snooze" || string(sent[0].Args) != `{"questionId":"qst_1","until":"2026-12-20T09:00:00Z"}` {
		t.Fatalf("snooze sent: %+v %s", sent, sent[0].Args)
	}
	sent, state = nil, "open"
	if _, err := callTool(t, tools, Public, "question_answer", map[string]any{"machine": "m1", "id": "qst_1", "action": "snooze"}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Op != "question.snooze" || string(sent[0].Args) != `{"questionId":"qst_1"}` {
		t.Fatalf("lifting a snooze sent: %+v %s", sent, sent[0].Args)
	}

	// It needs steering, on the account and on the machine, and the Inbox switch.
	sent, state, steer = nil, "open", false
	if _, err := callTool(t, tools, Public, "question_answer", args); err == nil || !strings.Contains(err.Error(), "read-only on build-box") {
		t.Fatalf("a machine without steer: %v", err)
	}
	steer = true
	for name, access := range map[string]Access{"reading only": {Enabled: true, Inbox: true}, "Inbox off": {Enabled: true, Steer: true}} {
		b.access = access
		if _, err := callTool(t, New(b, "https://outpost.example", "test", ""), Public, "question_answer", args); err == nil || len(sent) != 0 {
			t.Fatalf("%s: %v, sent %d", name, err, len(sent))
		}
	}
}
