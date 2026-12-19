//go:build unix

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	"github.com/andyjmorgan/outpost/internal/server"
)

// Inbox questions end to end: named agents on two machines, each reaching outpost-local as
// its harness would, the relay between them and the stand-in Claude CLI.

// The asking agent on box-b and the agent a question is handed to on box-a.
const (
	askerID = "agent_" + "a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce7a5ce"
	scoutID = "agent_" + "5c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c00"
)

// startInboxPair is two machines whose account has Inbox on.
func startInboxPair(t *testing.T) *pair {
	t.Helper()
	return startPair(t, true, func(s *server.Server) { s.Features = server.Features{server.FeatureInbox: true} })
}

// namedAgent saves a named agent on n in full access, so the stand-in CLI's command runs and
// its turns finish without anyone answering.
func (p *pair) namedAgent(n *node, id, name string) {
	p.t.Helper()
	if _, err := n.a.Sessions2.SaveAgent(p.ctx, id, filepath.Join(n.home, "work"),
		session.AgentSettings{Name: name, Job: "Test", Harness: "claude", Mode: session.ModeFullAccess}, "instructions"); err != nil {
		p.t.Fatal(err)
	}
}

// agentMCP is a named agent's outpost-local, attributed to its session as the machine
// attributes the harness's process.
type agentMCP struct {
	t  *testing.T
	cs *mcp.ClientSession
}

func (p *pair) mcpFor(n *node, sessionID string) *agentMCP {
	p.t.Helper()
	waitFor(p.t, n.id+" to have Inbox on", n.dir.InboxEnabled)
	sp := &openurl.Service{}
	sp.Bind(sp.Mint(localmcp.SessionHint+sessionID), os.Getpid())
	srv := &localmcp.Server{Router: n.a.Router, Hello: n.a.Hello, DeviceID: n.id, Owner: "dev", Spawns: sp, Directory: n.dir,
		Dialer: func(ctx context.Context, id, sessionID string) (mcptools.Conn, error) {
			c, err := n.table.DialSibling(ctx, id)
			if err != nil {
				return nil, err
			}
			return c.For(sessionID), nil
		}}
	dir, err := os.MkdirTemp("", "qmcp")
	must(p.t, err)
	p.t.Cleanup(func() { os.RemoveAll(dir) })
	must(p.t, srv.Listen(filepath.Join(dir, "mcp.sock")))
	ctx, cancel := context.WithCancel(p.ctx)
	p.t.Cleanup(cancel)
	go srv.Serve(ctx)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_ = localmcp.Bridge(srv.Path(), inR, outW)
		outW.Close()
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "harness"}, nil).Connect(p.ctx, &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	must(p.t, err)
	p.t.Cleanup(func() { cs.Close() })
	return &agentMCP{t: p.t, cs: cs}
}

// try calls a tool and gives its structured answer, or the error it reported.
func (m *agentMCP) try(name string, args any, out any) error {
	m.t.Helper()
	res, err := m.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		m.t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		var text []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text = append(text, tc.Text)
			}
		}
		return fmt.Errorf("%s", strings.Join(text, "\n"))
	}
	if out != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, out); err != nil {
			m.t.Fatalf("%s: %v in %s", name, err, raw)
		}
	}
	return nil
}

func (m *agentMCP) call(name string, args any, out any) {
	m.t.Helper()
	if err := m.try(name, args, out); err != nil {
		m.t.Fatalf("%s: %v", name, err)
	}
}

func (m *agentMCP) ask(args map[string]any) mcptools.QuestionFiled {
	m.t.Helper()
	var f mcptools.QuestionFiled
	m.call("question_ask", args, &f)
	return f
}

func (m *agentMCP) list() mcptools.Questions {
	m.t.Helper()
	var l mcptools.Questions
	m.call("questions_list", map[string]any{}, &l)
	return l
}

func (m *agentMCP) read(machine, id string) mcptools.Question {
	m.t.Helper()
	var q mcptools.Question
	m.call("question_read", map[string]any{"machine": machine, "id": id}, &q)
	return q
}

func evalsQuestion() map[string]any {
	return map[string]any{"key": "evals-4bit", "title": "Move nightly evals to the 4-bit build?", "body": "Three nights are in.",
		"resume": "If switch: point evals/nightly.yaml at the 4-bit build. If stay: delete the 4-bit build.", "recommended": "switch",
		"options": []map[string]any{{"id": "switch", "label": "Switch tonight"}, {"id": "stay", "label": "Stay on 8-bit"}}}
}

func find(l mcptools.Questions, id string) *mcptools.Question {
	for i := range l.Questions {
		if l.Questions[i].ID == id {
			return &l.Questions[i]
		}
	}
	return nil
}

// texts are the messages a session's conversation holds, oldest first.
func (p *pair) texts(n *node, sessionID string) []string {
	p.t.Helper()
	page, err := n.a.Sessions2.Page(p.ctx, sessionID, 1<<30, 500)
	must(p.t, err)
	var out []string
	for _, it := range page.Items {
		var m struct{ Text string }
		if json.Unmarshal(it.Body, &m) == nil && m.Text != "" {
			out = append(out, m.Text)
		}
	}
	return out
}

// answerBlock waits for the asking agent to be given the answer to id, and returns it.
func (p *pair) answerBlock(n *node, sessionID, id string) string {
	p.t.Helper()
	var block string
	waitFor(p.t, "the answer to reach "+sessionID, func() bool {
		for _, s := range p.texts(n, sessionID) {
			if strings.HasPrefix(s, `<outpost-answer question="`+id+`"`) {
				block = s
				return true
			}
		}
		return false
	})
	return block
}

// person runs a command as the owner's own browser.
func (p *pair) person(n *node, sessionID, op string, args map[string]any) error {
	raw, _ := json.Marshal(args)
	_, err := n.a.Sessions2.ExecuteAs(p.ctx, session.Command{ID: fmt.Sprintf("%s-%d", op, time.Now().UnixNano()), SessionID: sessionID, Op: op, Args: raw},
		session.Allowed{FullAccess: true, Paths: true, ClientID: "key-1", ClientName: "Chrome on studio-mac"})
	return err
}

// The whole hand-over (#492), over outpost-local on both machines: the agent on box-b asks,
// the person hands the question to Scout on box-a, Scout finds it in its own questions_list
// marked as its to decide, answers it across the relay, and the asker is given the answer
// with its resume note, put down to Scout. The question closes and is decided once only.
func TestAHandedOverQuestionIsDecidedByTheAgentOnAnotherMachine(t *testing.T) {
	p := startInboxPair(t)
	p.setLevel("box-a", "steer", p.b)
	p.namedAgent(p.b, askerID, "LLMOps")
	p.namedAgent(p.a, scoutID, "Scout")
	asker, scout := p.mcpFor(p.b, askerID), p.mcpFor(p.a, scoutID)

	filed := asker.ask(evalsQuestion())
	if !filed.Created || filed.Revision != 1 {
		t.Fatalf("filed: %+v", filed)
	}
	// Before it is handed over, Scout sees it and may not decide it.
	if q := find(scout.list(), filed.ID); q == nil || q.HandedTo != nil || q.MachineID != "box-b" {
		t.Fatalf("Scout's list before the hand-over: %+v", q)
	}
	answer := map[string]any{"machine": "box-b", "id": filed.ID, "revision": filed.Revision, "option": "stay", "text": "Shadow runs are too few."}
	if err := scout.try("question_answer", answer, nil); err == nil || !strings.Contains(err.Error(), "only the person") {
		t.Fatalf("Scout answered before it was handed the question: %v", err)
	}

	must(t, p.person(p.b, askerID, "question.delegate", map[string]any{"questionId": filed.ID,
		"to": map[string]string{"hostId": "box-a", "sessionId": scoutID, "name": "Scout"}}))

	// Scout gets it: its list says it is Scout's to decide, and the asker's note stays the
	// asker's.
	got := find(scout.list(), filed.ID)
	if got == nil || got.HandedTo == nil || !got.HandedTo.You || got.HandedTo.Name != "Scout" || got.HandedTo.MachineID != "box-a" || got.Agent != "LLMOps" {
		t.Fatalf("Scout's list after the hand-over: %+v", got)
	}
	read := scout.read("box-b", filed.ID)
	if read.Body != "Three nights are in." || read.Resume != "" || read.HandedTo == nil || !read.HandedTo.You {
		t.Fatalf("Scout's read: %+v", read)
	}
	// The asker sees it handed to someone else, not to itself.
	if q := asker.read("box-b", filed.ID); q.HandedTo == nil || q.HandedTo.You || q.Resume == "" {
		t.Fatalf("the asker's read: %+v", q)
	}

	var done mcptools.Question
	scout.call("question_answer", answer, &done)
	if r := done.Resolution; done.State != "answered" || r == nil || r.By != "delegate" || r.Via != "Scout" || r.Option == nil || r.Option.ID != "stay" {
		t.Fatalf("after Scout's answer: %+v, %+v", done, done.Resolution)
	}

	// The asker is given the answer, with its note to itself, as Scout's.
	block := p.answerBlock(p.b, askerID, filed.ID)
	for _, want := range []string{`outcome="answered" by="delegate" via="Scout"`, "If switch: point evals/nightly.yaml at the 4-bit build.",
		"Chosen: stay (Stay on 8-bit)", "Shadow runs are too few."} {
		if !strings.Contains(block, want) {
			t.Fatalf("the asker was told, without %q:\n%s", want, block)
		}
	}
	// And the original is closed for everyone: out of the open lists, decided once.
	if q := find(asker.list(), filed.ID); q != nil {
		t.Fatalf("still open for the asker: %+v", q)
	}
	if q := find(scout.list(), filed.ID); q != nil {
		t.Fatalf("still open for Scout: %+v", q)
	}
	if q := asker.read("box-b", filed.ID); q.State != "answered" || q.ClosedAt == nil || q.HandedTo != nil {
		t.Fatalf("the asker's read after: %+v", q)
	}
	if err := scout.try("question_answer", map[string]any{"machine": "box-b", "id": filed.ID, "revision": filed.Revision, "option": "switch"}, nil); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("a second answer: %v", err)
	}
	// Once: the stand-in CLI's reply quotes the block back, so count only messages that are it.
	told := 0
	for _, s := range p.texts(p.b, askerID) {
		if strings.HasPrefix(s, `<outpost-answer question="`+filed.ID+`"`) {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("the asker was told %d times", told)
	}
}

// questions_list on one machine lists the questions on the account's other machines, at the
// level the person set for each: view and steer list them (with nobody's note to itself),
// steer is still not enough to answer one that was not handed over, and a machine no
// browser has confirmed, or with machine-to-machine access off, is not asked.
func TestQuestionsListShowsOtherMachinesAtTheirLevel(t *testing.T) {
	p := startInboxPair(t)
	p.namedAgent(p.a, scoutID, "Scout")
	p.namedAgent(p.b, askerID, "LLMOps")
	onA, onB := p.mcpFor(p.a, scoutID), p.mcpFor(p.b, askerID)
	theirs := onB.ask(evalsQuestion())
	mine := onA.ask(map[string]any{"key": "cert", "title": "Renew the certificate early?",
		"options": []map[string]any{{"id": "yes", "label": "Renew"}, {"id": "no", "label": "Wait"}}})

	listed := func(m *agentMCP, want ...string) mcptools.Questions {
		t.Helper()
		l := m.list()
		if len(l.Questions) != len(want) {
			t.Fatalf("listed %+v, want %v", l.Questions, want)
		}
		for _, id := range want {
			if find(l, id) == nil {
				t.Fatalf("%s not listed in %+v", id, l.Questions)
			}
		}
		return l
	}

	// View (the default): box-a lists box-b's question by its machine, and box-b lists box-a's.
	l := listed(onA, mine.ID, theirs.ID)
	if q := find(l, theirs.ID); q.MachineID != "box-b" || q.Agent != "LLMOps" || q.Resume != "" || q.Title != "Move nightly evals to the 4-bit build?" {
		t.Fatalf("box-b's question from box-a: %+v", q)
	}
	if len(l.Skipped) != 0 {
		t.Fatalf("skipped at view: %+v", l.Skipped)
	}
	listed(onB, mine.ID, theirs.ID)
	if q := onA.read("box-b", theirs.ID); q.Body != "Three nights are in." || q.Resume != "" {
		t.Fatalf("read from box-a at view: %+v", q)
	}
	answer := map[string]any{"machine": "box-b", "id": theirs.ID, "revision": theirs.Revision, "option": "stay"}
	if err := onA.try("question_answer", answer, nil); err == nil {
		t.Fatal("answered another machine's question at view")
	}

	// Steer: still listed, and still not this agent's to answer.
	p.setLevel("box-a", "steer", p.b)
	listed(onA, mine.ID, theirs.ID)
	if err := onA.try("question_answer", answer, nil); err == nil || !strings.Contains(err.Error(), "only the person") {
		t.Fatalf("answered a question not handed over at steer: %v", err)
	}

	// A machine no browser has confirmed is not asked; this machine's own still are.
	p.a.dir.SetTrusted(nil)
	l = listed(onA, mine.ID)
	if len(l.Skipped) != 1 || l.Skipped[0].ID != "box-b" {
		t.Fatalf("skipped when not confirmed: %+v", l.Skipped)
	}
	p.vouch()
	listed(onA, mine.ID, theirs.ID)

	// Lowered back to view, still listed.
	p.setLevel("box-a", "view", p.b)
	listed(onA, mine.ID, theirs.ID)
	if q := find(onB.list(), theirs.ID); q == nil || q.State != "open" {
		t.Fatalf("box-b's question after all that: %+v", q)
	}
}

// With machine-to-machine access off on the server, questions_list asks this machine alone.
func TestQuestionsListWithSiblingAccessOff(t *testing.T) {
	p := startPair(t, false, func(s *server.Server) { s.Features = server.Features{server.FeatureInbox: true} })
	p.namedAgent(p.a, scoutID, "Scout")
	p.namedAgent(p.b, askerID, "LLMOps")
	onA, onB := p.mcpFor(p.a, scoutID), p.mcpFor(p.b, askerID)
	theirs := onB.ask(evalsQuestion())
	l := onA.list()
	if find(l, theirs.ID) != nil || len(l.Questions) != 0 {
		t.Fatalf("listed another machine's question with access off: %+v", l)
	}
}

// The edges of asking, through the tools as an agent calls them: an agent may not answer its
// own question; asking again under the key with the same title and a changed body keeps the
// id and raises the revision; new options replace the question; askAgainAfter alerts once
// more when it comes due, through the relay's timer.
func TestAskingEdgesThroughTheTools(t *testing.T) {
	p := startInboxPair(t)
	p.namedAgent(p.b, askerID, "LLMOps")
	asker := p.mcpFor(p.b, askerID)
	first := asker.ask(evalsQuestion())
	if al := <-p.b.alerts; al.QuestionID != first.ID {
		t.Fatalf("alert: %+v", al)
	}

	// Its own question is not the asker's to answer, drop or snooze: the machine refuses (403).
	for _, action := range []string{"answer", "drop", "snooze"} {
		err := asker.try("question_answer", map[string]any{"machine": "box-b", "id": first.ID, "revision": first.Revision, "option": "switch", "action": action}, nil)
		if err == nil || !strings.Contains(err.Error(), "only the person") {
			t.Fatalf("the asker's own %s: %v", action, err)
		}
	}
	if q := asker.read("box-b", first.ID); q.State != "open" {
		t.Fatalf("after the asker's own answer: %+v", q)
	}

	// The same title with a changed body: the same question at the next revision, no new alert.
	again := evalsQuestion()
	again["body"] = "Four nights are in."
	var res mcptools.QuestionFiled
	asker.call("question_ask", again, &res)
	if res.Created || res.ID != first.ID || res.Revision != 2 || !strings.Contains(res.Note, "already open under this key") {
		t.Fatalf("asked again with a new body: %+v", res)
	}
	// The same again exactly changes nothing.
	asker.call("question_ask", again, &res)
	if res.Created || res.ID != first.ID || res.Revision != 2 {
		t.Fatalf("asked again unchanged: %+v", res)
	}
	// An answer to the old revision is refused.
	if err := p.person(p.b, askerID, "question.answer", map[string]any{"questionId": first.ID, "revision": 1, "option": "stay"}); err == nil {
		t.Fatal("an answer to revision 1 was taken at revision 2")
	}

	// New options: another question, and the old one is superseded by it.
	replaced := evalsQuestion()
	replaced["options"] = []map[string]any{{"id": "switch", "label": "Switch tonight"}, {"id": "stay", "label": "Stay on 8-bit"}, {"id": "shadow", "label": "Shadow a week"}}
	next := asker.ask(replaced)
	if !next.Created || next.ID == first.ID || next.Revision != 1 {
		t.Fatalf("new options: %+v", next)
	}
	if old := asker.read("box-b", first.ID); old.State != "superseded" || old.SupersededBy != next.ID {
		t.Fatalf("the old question: %+v", old)
	}
	if l := asker.list(); len(l.Questions) != 1 || l.Questions[0].ID != next.ID {
		t.Fatalf("open after replacing: %+v", l.Questions)
	}
	if al := <-p.b.alerts; al.QuestionID != next.ID {
		t.Fatalf("alert for the replacement: %+v", al)
	}

	// askAgainAfter: not a time, or in the past, is refused; a time soon alerts once more.
	bad := evalsQuestion()
	bad["key"], bad["askAgainAfter"] = "later", "tomorrow"
	if err := asker.try("question_ask", bad, nil); err == nil || !strings.Contains(err.Error(), "askAgainAfter") {
		t.Fatalf("askAgainAfter tomorrow: %v", err)
	}
	bad["askAgainAfter"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := asker.try("question_ask", bad, nil); err == nil || !strings.Contains(err.Error(), "future") {
		t.Fatalf("askAgainAfter in the past: %v", err)
	}
	soon := time.Now().Add(2 * time.Second).UTC().Truncate(time.Second).Add(time.Second)
	timed := map[string]any{"key": "cert", "title": "Renew the certificate early?", "askAgainAfter": soon.Format(time.RFC3339),
		"options": []map[string]any{{"id": "yes", "label": "Renew"}, {"id": "no", "label": "Wait"}}}
	cert := asker.ask(timed)
	if al := <-p.b.alerts; al.QuestionID != cert.ID {
		t.Fatalf("first alert: %+v", al)
	}
	if q := asker.read("box-b", cert.ID); q.AskAgainAt == nil || !q.AskAgainAt.Equal(soon) {
		t.Fatalf("askAgainAt: %+v", q.AskAgainAt)
	}
	select {
	case al := <-p.b.alerts:
		if al.QuestionID != cert.ID {
			t.Fatalf("asked again for %+v", al)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("not asked again")
	}
	q := asker.read("box-b", cert.ID)
	if q.State != "open" || q.AskAgainAt != nil {
		t.Fatalf("after asking again: %+v", q)
	}
	var steps []string
	for _, h := range q.History {
		steps = append(steps, string(h.Type))
	}
	if got := strings.Join(steps, ","); strings.Count(got, "alerted") != 2 {
		t.Fatalf("history: %s", got)
	}
	select {
	case al := <-p.b.alerts:
		t.Fatalf("asked a third time: %+v", al)
	case <-time.After(time.Second):
	}
}

// An answer that comes after the asking agent compacted its conversation still carries the
// note it wrote for itself: the note is the machine's, not the conversation's.
func TestAnAnswerAfterCompactingCarriesTheResumeNote(t *testing.T) {
	p := startInboxPair(t)
	p.namedAgent(p.b, askerID, "LLMOps")
	asker := p.mcpFor(p.b, askerID)
	filed := asker.ask(evalsQuestion())

	// The compact command the host queues after a run (warmcompact.go), sent as a turn.
	sessions := p.b.a.Sessions2
	raw, _ := json.Marshal(map[string]any{"messageId": "msg_compact", "text": "/compact Keep the latest assignment.", "images": []string{}, "delivery": "queue"})
	_, err := sessions.ExecuteAs(p.ctx, session.Command{ID: "compact-1", SessionID: askerID, Op: "turn.send", Args: raw}, session.Everything)
	must(t, err)
	// The stand-in CLI asks to run a command on every prompt; the person allows it.
	waitFor(t, "the compaction turn to finish", func() bool {
		page, err := sessions.Page(p.ctx, askerID, 1<<30, 100)
		if err != nil || len(page.Turns) != 1 {
			return false
		}
		for _, r := range page.Requests {
			if r.Status == session.RequestPending {
				_ = p.person(p.b, askerID, "request.answer", map[string]any{"requestId": r.ID, "decision": "accept"})
			}
		}
		return page.Turns[0].Status == session.TurnCompleted
	})

	must(t, p.person(p.b, askerID, "question.answer", map[string]any{"questionId": filed.ID, "revision": filed.Revision, "option": "switch"}))
	block := p.answerBlock(p.b, askerID, filed.ID)
	if !strings.Contains(block, "Your note to yourself when you asked:\nIf switch: point evals/nightly.yaml at the 4-bit build. If stay: delete the 4-bit build.") ||
		!strings.Contains(block, `by="operator"`) || !strings.Contains(block, "Chosen: switch (Switch tonight)") {
		t.Fatalf("the answer after compacting:\n%s", block)
	}
	waitFor(t, "the answer's turn", func() bool {
		page, err := sessions.Page(p.ctx, askerID, 1<<30, 100)
		return err == nil && len(page.Turns) == 2 && page.Turns[1].Trigger == "answer"
	})
}

// A question handed to an agent on another machine is that agent's to decide at the level
// machines start at (view): the person's hand-over is what lets it answer.
func TestAHandedOverQuestionIsAnsweredAtViewLevel(t *testing.T) {
	p := startInboxPair(t)
	p.namedAgent(p.b, askerID, "LLMOps")
	p.namedAgent(p.a, scoutID, "Scout")
	asker, scout := p.mcpFor(p.b, askerID), p.mcpFor(p.a, scoutID)
	filed := asker.ask(evalsQuestion())
	answer := map[string]any{"machine": "box-b", "id": filed.ID, "revision": filed.Revision, "option": "stay"}
	// Before the hand-over, view lets Scout's machine through and the asker's machine refuses.
	if err := scout.try("question_answer", answer, nil); err == nil || !strings.Contains(err.Error(), "only the person") {
		t.Fatalf("Scout before the hand-over: %v", err)
	}
	must(t, p.person(p.b, askerID, "question.delegate", map[string]any{"questionId": filed.ID,
		"to": map[string]string{"hostId": "box-a", "sessionId": scoutID, "name": "Scout"}}))
	if q := find(scout.list(), filed.ID); q == nil || q.HandedTo == nil || !q.HandedTo.You {
		t.Fatalf("Scout's list: %+v", q)
	}
	// The hand-over grants deciding this question, not snoozing it.
	if err := scout.try("question_answer", map[string]any{"machine": "box-b", "id": filed.ID, "action": "snooze", "until": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}, nil); err == nil {
		t.Fatal("Scout snoozed at view")
	}
	var done mcptools.Question
	scout.call("question_answer", answer, &done)
	if done.State != "answered" || done.Resolution == nil || done.Resolution.Via != "Scout" {
		t.Fatalf("after Scout's answer: %+v", done)
	}
	if block := p.answerBlock(p.b, askerID, filed.ID); !strings.Contains(block, `via="Scout"`) {
		t.Fatalf("the asker was told:\n%s", block)
	}
}

// #503: a handed-over question can be dropped at view too.
func TestAHandedOverQuestionIsDroppedAtViewLevel(t *testing.T) {
	p := startInboxPair(t)
	p.namedAgent(p.b, askerID, "LLMOps")
	p.namedAgent(p.a, scoutID, "Scout")
	asker, scout := p.mcpFor(p.b, askerID), p.mcpFor(p.a, scoutID)
	filed := asker.ask(evalsQuestion())
	must(t, p.person(p.b, askerID, "question.delegate", map[string]any{"questionId": filed.ID,
		"to": map[string]string{"hostId": "box-a", "sessionId": scoutID, "name": "Scout"}}))
	var done mcptools.Question
	scout.call("question_answer", map[string]any{"machine": "box-b", "id": filed.ID, "action": "drop"}, &done)
	if done.State != "dropped" {
		t.Fatalf("after Scout's drop: %+v", done)
	}
}
