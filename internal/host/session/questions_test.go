package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// questionRig is a service with two named agents (ses_a, ses_b) and a coding session (ses_w).
type questionRig struct {
	t      *testing.T
	ctx    context.Context
	store  *Store
	svc    *Service
	alerts []QuestionAlert
}

func newQuestionRig(t *testing.T) *questionRig {
	t.Helper()
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	r := &questionRig{t: t, ctx: ctx, store: store, svc: New(store)}
	t.Cleanup(func() { r.svc.Close() })
	r.svc.NotifyQuestion = func(_ context.Context, a QuestionAlert) error {
		r.alerts = append(r.alerts, a)
		return nil
	}
	now := time.Now().UTC()
	agent := func(id, name string) *Session {
		return &Session{ID: id, Title: &name, Harness: HarnessClaude, Cwd: "/tmp", Mode: ModeAuto, Status: StatusIdle,
			Agent: &AgentProfile{Job: "j", Revision: "r"}, CreatedAt: now, UpdatedAt: now}
	}
	worker := &Session{ID: "ses_w", Harness: HarnessClaude, Cwd: "/tmp", Mode: ModeAuto, Status: StatusIdle, CreatedAt: now, UpdatedAt: now}
	if _, err := store.Commit(ctx, Write{Changes: []any{agent("ses_a", "LLMOps"), agent("ses_b", "SRE"), worker}}); err != nil {
		t.Fatal(err)
	}
	return r
}

func from(session string) rpc.Caller {
	return rpc.LocalSessionCaller("box", session, []string{peer.ScopeView, peer.ScopeSteer})
}

func twoOptions() []wire.QuestionOption {
	return []wire.QuestionOption{{ID: "switch", Label: "Switch tonight", Description: wire.Ptr("Keep the old build until 25 Dec.")}, {ID: "stay", Label: "Stay on 8-bit"}}
}

func ask(key, title string) *wire.QuestionsAskParams {
	return &wire.QuestionsAskParams{Key: key, Title: title, Body: wire.Ptr("Three nights of shadow runs are in."), Options: twoOptions(), Recommended: wire.Ptr("switch")}
}

func (r *questionRig) ask(session string, p *wire.QuestionsAskParams) wire.QuestionsAskResult {
	r.t.Helper()
	res, err := r.svc.AskQuestion(r.ctx, from(session), p)
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

func (r *questionRig) stored(id string) InboxQuestion {
	r.t.Helper()
	q, err := r.store.Question(r.ctx, id)
	if err != nil || q == nil {
		r.t.Fatalf("question %s: %v, %v", id, q, err)
	}
	return *q
}

func (r *questionRig) steps(id string) []string {
	r.t.Helper()
	events, err := r.store.QuestionEvents(r.ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

func refused(t *testing.T, what, code string, err error) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("%s: want %s, got %v", what, code, err)
	}
}

// A question is filed only by a named agent's own chat, which the machine tells from the
// calling process: never a browser, the MCP key, another machine or a coding session.
func TestOnlyANamedAgentsOwnChatFilesAQuestion(t *testing.T) {
	r := newQuestionRig(t)
	for name, caller := range map[string]rpc.Caller{
		"a browser":               {Scopes: []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeAdmin}},
		"the MCP key":             {Scopes: []string{peer.ScopeView, peer.ScopeSteer}, Delegated: true, Name: peer.MCPName},
		"another machine":         {Scopes: []string{peer.ScopeView, peer.ScopeSteer}, Kind: rpc.CallerSibling, Device: "other"},
		"outpost-local unlinked":  rpc.LocalCaller("box", []string{peer.ScopeSteer}),
		"a coding session":        from("ses_w"),
		"a session that is gone":  from("ses_none"),
		"a session id as a param": {Scopes: []string{peer.ScopeSteer}, Kind: rpc.CallerKey, SessionID: "ses_a"},
	} {
		_, err := r.svc.AskQuestion(r.ctx, caller, ask("k", "Move?"))
		refused(t, name+" asking", "forbidden", err)
		_, err = r.svc.WithdrawQuestion(r.ctx, caller, &wire.QuestionsWithdrawParams{Key: wire.Ptr("k")})
		refused(t, name+" withdrawing", "forbidden", err)
	}
	if qs, _ := r.store.ListQuestions(r.ctx, false, ""); len(qs) != 0 || len(r.alerts) != 0 {
		t.Fatalf("a refused caller filed %d questions and sent %d alerts", len(qs), len(r.alerts))
	}
	// With the account's Inbox off, nobody files one.
	r.svc.Questions = func() bool { return false }
	_, err := r.svc.AskQuestion(r.ctx, from("ses_a"), ask("k", "Move?"))
	refused(t, "Inbox off", "forbidden", err)
}

// The key is the dedupe: the same call twice is one question and one alert, a changed card
// updates it in place, and only other options make another question.
func TestAskingAgainUnderAKeyUpdatesOrReplaces(t *testing.T) {
	r := newQuestionRig(t)
	sub, _, _, err := r.svc.WatchInbox(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer r.svc.inbox.unsubscribe(sub)

	first := r.ask("ses_a", ask("evals-4bit", "Move nightly evals to the 4-bit build?"))
	if !first.Created || first.Revision != 1 || first.State != wire.QuestionStateOpen || first.Key != "evals-4bit" {
		t.Fatalf("first ask: %+v", first)
	}
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionAdded || ev.ID != first.ID || ev.Question == nil {
		t.Fatalf("event: %+v", ev)
	}
	if len(r.alerts) != 1 || r.alerts[0].QuestionID != first.ID || r.alerts[0].SessionID != "ses_a" ||
		!strings.Contains(r.alerts[0].Body, "1. **Switch tonight** (recommended): Keep the old build until 25 Dec.") {
		t.Fatalf("alerts: %+v", r.alerts)
	}

	// The same again: nothing changes, nothing alerts.
	again := r.ask("ses_a", ask("evals-4bit", "Move nightly evals to the 4-bit build?"))
	if again.Created || again.ID != first.ID || again.Revision != 1 {
		t.Fatalf("same ask: %+v", again)
	}
	// A changed title is the same question at the next revision, with no second alert.
	titled := r.ask("ses_a", ask("evals-4bit", "Move the nightly evals to 4-bit?"))
	if titled.Created || titled.ID != first.ID || titled.Revision != 2 {
		t.Fatalf("retitled: %+v", titled)
	}
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionUpdated || ev.Question.Title != "Move the nightly evals to 4-bit?" {
		t.Fatalf("event: %+v", ev)
	}
	// The agent's note to itself and the lock-screen line are not the card: no new revision.
	noted := ask("evals-4bit", "Move the nightly evals to 4-bit?")
	noted.Resume, noted.Message = wire.Ptr("If switch: flip the job and delete the 8-bit build on 25 Dec."), wire.Ptr("LLMOps has a question")
	if res := r.ask("ses_a", noted); res.Revision != 2 || res.Created {
		t.Fatalf("resume alone: %+v", res)
	}
	if q := r.stored(first.ID); q.Resume == "" || q.Message != "LLMOps has a question" {
		t.Fatalf("resume and message were not saved: %+v", q)
	}
	if got := r.steps(first.ID); fmt.Sprint(got) != "[filed alerted updated]" || len(r.alerts) != 1 {
		t.Fatalf("history %v, %d alerts", got, len(r.alerts))
	}

	// Other options are another question under the key: the old one is superseded, the new one
	// keeps the time the decision was first asked for, and the person is alerted to it.
	asked := r.stored(first.ID).AskedAt
	replaced := ask("evals-4bit", "Move the nightly evals to 4-bit?")
	replaced.Options = append(twoOptions(), wire.QuestionOption{ID: "shadow", Label: "Shadow for another week"})
	next := r.ask("ses_a", replaced)
	if !next.Created || next.ID == first.ID || next.Revision != 1 {
		t.Fatalf("replaced: %+v", next)
	}
	old, fresh := r.stored(first.ID), r.stored(next.ID)
	if old.State != QuestionSuperseded || old.SupersededBy != next.ID || old.ClosedAt == nil || !fresh.AskedAt.Equal(asked) || !fresh.Open() {
		t.Fatalf("old %+v\nnew %+v", old, fresh)
	}
	if len(r.alerts) != 2 || r.alerts[1].QuestionID != next.ID {
		t.Fatalf("alerts: %+v", r.alerts)
	}
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionAdded || ev.ID != next.ID {
		t.Fatalf("event: %+v", ev)
	}
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionUpdated || ev.ID != first.ID || ev.Question.State != QuestionSuperseded {
		t.Fatalf("event: %+v", ev)
	}

	// supersedes closes the agent's other open questions it names, and alert none stays quiet.
	other := r.ask("ses_a", ask("cert", "Renew the certificate early?"))
	theirs := r.ask("ses_b", ask("cert", "Renew the certificate early?"))
	merged := ask("january", "What to do before January?")
	merged.Supersedes, merged.Alert = []string{"cert", "january", "none-such"}, wire.Ptr("none")
	alerts := len(r.alerts)
	res := r.ask("ses_a", merged)
	if got := r.stored(other.ID); got.State != QuestionSuperseded || got.SupersededBy != res.ID {
		t.Fatalf("superseded by key: %+v", got)
	}
	if got := r.stored(theirs.ID); !got.Open() {
		t.Fatalf("another agent's question under the same key was closed: %+v", got)
	}
	if len(r.alerts) != alerts {
		t.Fatalf("alert none alerted: %+v", r.alerts[alerts:])
	}
	if got := r.steps(res.ID); fmt.Sprint(got) != "[filed]" {
		t.Fatalf("a quiet question's history: %v", got)
	}
}

func TestWithdrawingAQuestion(t *testing.T) {
	r := newQuestionRig(t)
	mine := r.ask("ses_a", ask("cert", "Renew the certificate early?"))
	theirs := r.ask("ses_b", ask("cert", "Renew the certificate early?"))

	// Only its own: another agent's id is no question of this one's.
	_, err := r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{ID: &theirs.ID})
	refused(t, "another agent's question", "not_found", err)
	_, err = r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{})
	refused(t, "neither id nor key", "invalid", err)

	res, err := r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{Key: wire.Ptr("cert")})
	if err != nil || res.ID != mine.ID || res.State != wire.QuestionStateWithdrawn || res.Created {
		t.Fatalf("withdraw: %+v, %v", res, err)
	}
	if got := r.steps(mine.ID); fmt.Sprint(got) != "[filed alerted withdrawn]" {
		t.Fatalf("history: %v", got)
	}
	// Closed, it is answered as it stands, by id; by key there is nothing open any more.
	res, err = r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{ID: &mine.ID})
	if err != nil || res.State != wire.QuestionStateWithdrawn || len(r.steps(mine.ID)) != 3 {
		t.Fatalf("withdraw again: %+v, %v", res, err)
	}
	_, err = r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{Key: wire.Ptr("cert")})
	refused(t, "no open question under the key", "not_found", err)
	// A closed question frees its key: asking again opens a new one.
	if again := r.ask("ses_a", ask("cert", "Renew the certificate early?")); !again.Created || again.ID == mine.ID {
		t.Fatalf("asking again: %+v", again)
	}
	if got := r.stored(theirs.ID); !got.Open() {
		t.Fatalf("the other agent's question: %+v", got)
	}
}

// Anyone with view lists and reads questions. The resume note is the asking agent's own.
func TestReadingQuestions(t *testing.T) {
	r := newQuestionRig(t)
	p := ask("evals-4bit", "Move nightly evals to the 4-bit build?")
	p.Resume = wire.Ptr("If switch: flip the job.")
	open := r.ask("ses_a", p)
	closed := r.ask("ses_b", ask("cert", "Renew the certificate early?"))
	if _, err := r.svc.WithdrawQuestion(r.ctx, from("ses_b"), &wire.QuestionsWithdrawParams{ID: &closed.ID}); err != nil {
		t.Fatal(err)
	}

	list, err := r.svc.ListQuestions(r.ctx, &wire.QuestionsListParams{})
	if err != nil || len(list.Questions) != 1 {
		t.Fatalf("open questions: %+v, %v", list, err)
	}
	row := list.Questions[0]
	if row.ID != open.ID || row.Body != nil || row.Resume != nil || row.History != nil || wire.Val(row.AgentName, "") != "LLMOps" ||
		len(row.Options) != 2 || wire.Val(row.Recommended, "") != "switch" || !row.FreeText {
		t.Fatalf("row: %+v", row)
	}
	all, err := r.svc.ListQuestions(r.ctx, &wire.QuestionsListParams{State: wire.Ptr("all")})
	if err != nil || len(all.Questions) != 2 {
		t.Fatalf("all questions: %+v, %v", all, err)
	}
	one, err := r.svc.ListQuestions(r.ctx, &wire.QuestionsListParams{State: wire.Ptr("all"), SessionID: wire.Ptr("ses_b")})
	if err != nil || len(one.Questions) != 1 || one.Questions[0].ID != closed.ID {
		t.Fatalf("one agent's: %+v, %v", one, err)
	}
	_, err = r.svc.ListQuestions(r.ctx, &wire.QuestionsListParams{State: wire.Ptr("closed")})
	refused(t, "an unknown state", "invalid", err)

	mcp := rpc.Caller{Scopes: []string{peer.ScopeView}, Delegated: true, Name: peer.MCPName}
	for name, c := range map[string]struct {
		caller rpc.Caller
		resume bool
	}{
		"the agent that asked": {from("ses_a"), true},
		"another agent":        {from("ses_b"), false},
		"the MCP key":          {mcp, false},
		"a browser":            {rpc.Caller{Scopes: []string{peer.ScopeView, peer.ScopeAdmin}}, false},
		"another machine":      {rpc.Caller{Scopes: []string{peer.ScopeView}, Kind: rpc.CallerSibling, Device: "other", SessionID: "ses_a"}, false},
	} {
		got, err := r.svc.ReadQuestion(r.ctx, c.caller, open.ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if wire.Val(got.Body, "") == "" || len(got.History) != 2 || got.History[0].Type != "filed" || got.History[0].ActorKind != "agent" ||
			wire.Val(got.History[0].ActorName, "") != "LLMOps" || got.History[1].ActorKind != "host" {
			t.Fatalf("%s read: %+v", name, got)
		}
		if (got.Resume != nil) != c.resume {
			t.Fatalf("%s: resume %v, want it %t", name, got.Resume, c.resume)
		}
	}
	_, err = r.svc.ReadQuestion(r.ctx, mcp, "qst_none")
	refused(t, "no such question", "not_found", err)

	// The person's own apps get every question kept, never with a resume note.
	sub, _, questions, err := r.svc.WatchInbox(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer r.svc.inbox.unsubscribe(sub)
	if len(questions) != 2 {
		t.Fatalf("inbox.watch questions: %+v", questions)
	}
	for _, q := range questions {
		if w := q.wireCard(); w.Resume != nil || w.History != nil {
			t.Fatalf("a card carries the agent's own note: %+v", w)
		}
	}
}

func TestSeveralQuestionsOnOneCard(t *testing.T) {
	r := newQuestionRig(t)
	parts := func() []wire.QuestionPart {
		return []wire.QuestionPart{
			{ID: "build", Header: "Build", Text: "Which build runs the evals?", Options: twoOptions(), Recommended: wire.Ptr("switch")},
			{ID: "old", Header: "Old build", Text: "What happens to the 8-bit build?", Options: []wire.QuestionOption{{ID: "keep", Label: "Keep"}, {ID: "delete", Label: "Delete"}}, FreeText: wire.Ptr(false)},
		}
	}
	card := &wire.QuestionsAskParams{Key: "evals", Title: "The nightly evals", Questions: parts()}
	res := r.ask("ses_a", card)
	q := r.stored(res.ID)
	if len(q.Parts) != 2 || len(q.Options) != 0 || !q.Parts[0].FreeText || q.Parts[1].FreeText || q.Parts[0].Recommended != "switch" {
		t.Fatalf("stored card: %+v", q)
	}
	if w := q.wireCard(); len(w.Questions) != 2 || w.Options == nil || len(w.Options) != 0 {
		t.Fatalf("wire card: %+v", w)
	}
	if !strings.Contains(r.alerts[0].Body, "**Which build runs the evals?**") || !strings.Contains(r.alerts[0].Body, "2. **Delete**") {
		t.Fatalf("note body: %s", r.alerts[0].Body)
	}
	// Rewording one question keeps the card; another option in any of them replaces it.
	reworded := &wire.QuestionsAskParams{Key: "evals", Title: "The nightly evals", Questions: parts()}
	reworded.Questions[1].Text = "Keep or delete the 8-bit build?"
	if again := r.ask("ses_a", reworded); again.ID != res.ID || again.Revision != 2 {
		t.Fatalf("reworded: %+v", again)
	}
	more := &wire.QuestionsAskParams{Key: "evals", Title: "The nightly evals", Questions: parts()}
	more.Questions[1].Text = "Keep or delete the 8-bit build?"
	more.Questions[1].Options = append(more.Questions[1].Options, wire.QuestionOption{ID: "archive", Label: "Archive"})
	if next := r.ask("ses_a", more); next.ID == res.ID || !next.Created || r.stored(res.ID).State != QuestionSuperseded {
		t.Fatalf("another option: %+v", next)
	}
	// One question and a card of several are different questions too.
	single := ask("evals", "The nightly evals")
	if next := r.ask("ses_a", single); !next.Created || len(r.stored(next.ID).Parts) != 0 {
		t.Fatalf("back to one question: %+v", next)
	}
}

func TestAQuestionIsChecked(t *testing.T) {
	r := newQuestionRig(t)
	long := strings.Repeat("x", 400)
	for name, change := range map[string]func(p *wire.QuestionsAskParams){
		"no key":                  func(p *wire.QuestionsAskParams) { p.Key = "  " },
		"a long key":              func(p *wire.QuestionsAskParams) { p.Key = long },
		"no title":                func(p *wire.QuestionsAskParams) { p.Title = "" },
		"a long title":            func(p *wire.QuestionsAskParams) { p.Title = long },
		"a body over 32 KiB":      func(p *wire.QuestionsAskParams) { p.Body = wire.Ptr(strings.Repeat("x", 32<<10+1)) },
		"a resume over 4 KiB":     func(p *wire.QuestionsAskParams) { p.Resume = wire.Ptr(strings.Repeat("x", 4<<10+1)) },
		"a long message":          func(p *wire.QuestionsAskParams) { p.Message = &long },
		"one option":              func(p *wire.QuestionsAskParams) { p.Options = p.Options[:1] },
		"no options":              func(p *wire.QuestionsAskParams) { p.Options = nil },
		"five options":            func(p *wire.QuestionsAskParams) { p.Options = append(append(p.Options, p.Options...), p.Options[0]) },
		"two options with one id": func(p *wire.QuestionsAskParams) { p.Options[1].ID = "switch" },
		"an option without label": func(p *wire.QuestionsAskParams) { p.Options[0].Label = "" },
		"a long description":      func(p *wire.QuestionsAskParams) { p.Options[0].Description = &long },
		"a stranger recommended":  func(p *wire.QuestionsAskParams) { p.Recommended = wire.Ptr("maybe") },
		"an unknown alert":        func(p *wire.QuestionsAskParams) { p.Alert = wire.Ptr("later") },
		"too many superseded":     func(p *wire.QuestionsAskParams) { p.Supersedes = strings.Split("a b c d e f g h i", " ") },
		"options and questions": func(p *wire.QuestionsAskParams) {
			p.Questions = []wire.QuestionPart{{ID: "a", Header: "A", Text: "A?", Options: twoOptions()}, {ID: "b", Header: "B", Text: "B?", Options: twoOptions()}}
		},
		"one question in questions": func(p *wire.QuestionsAskParams) {
			p.Options, p.Recommended = nil, nil
			p.Questions = []wire.QuestionPart{{ID: "a", Header: "A", Text: "A?", Options: twoOptions()}}
		},
		"two questions with one id": func(p *wire.QuestionsAskParams) {
			p.Options, p.Recommended = nil, nil
			p.Questions = []wire.QuestionPart{{ID: "a", Header: "A", Text: "A?", Options: twoOptions()}, {ID: "a", Header: "B", Text: "B?", Options: twoOptions()}}
		},
		"a long header": func(p *wire.QuestionsAskParams) {
			p.Options, p.Recommended = nil, nil
			p.Questions = []wire.QuestionPart{{ID: "a", Header: "Thirteen chars", Text: "A?", Options: twoOptions()}, {ID: "b", Header: "B", Text: "B?", Options: twoOptions()}}
		},
	} {
		p := ask("k", "Move?")
		change(p)
		_, err := r.svc.AskQuestion(r.ctx, from("ses_a"), p)
		refused(t, name, "invalid", err)
	}
	if qs, _ := r.store.ListQuestions(r.ctx, false, ""); len(qs) != 0 {
		t.Fatalf("a refused question was filed: %+v", qs)
	}
}

// Questions are kept as Inbox notes are: 20 for an agent, a closed one 7 days after it closed,
// and any 30 days after it was asked.
func TestQuestionCapsAndRetention(t *testing.T) {
	r := newQuestionRig(t)
	sub, _, _, err := r.svc.WatchInbox(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer r.svc.inbox.unsubscribe(sub)
	var ids []string
	for i := range InboxMaxNotesPerSess {
		ids = append(ids, r.ask("ses_a", ask(fmt.Sprintf("k%02d", i), "Move?")).ID)
		// Asked a minute apart, oldest first.
		if _, err := r.store.db.Exec(`UPDATE inbox_questions SET created_at=? WHERE id=?`, ts(time.Now().Add(time.Duration(i-100)*time.Minute)), ids[i]); err != nil {
			t.Fatal(err)
		}
		<-sub.C
	}
	// A closed question goes before an open one, however old the open one is.
	if _, err := r.svc.WithdrawQuestion(r.ctx, from("ses_a"), &wire.QuestionsWithdrawParams{ID: &ids[7]}); err != nil {
		t.Fatal(err)
	}
	<-sub.C
	over := r.ask("ses_a", ask("k-over", "Move?"))
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionAdded || ev.ID != over.ID {
		t.Fatalf("event: %+v", ev)
	}
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionRemoved || ev.ID != ids[7] {
		t.Fatalf("want the closed question removed, got %+v", ev)
	}
	// With none closed, the oldest asked goes.
	r.ask("ses_a", ask("k-over-2", "Move?"))
	<-sub.C
	if ev := <-sub.C; ev.Type != wire.InboxEventTypeQuestionRemoved || ev.ID != ids[0] {
		t.Fatalf("want the oldest question removed, got %+v", ev)
	}
	kept, _ := r.store.ListQuestions(r.ctx, false, "ses_a")
	if len(kept) != InboxMaxNotesPerSess {
		t.Fatalf("kept %d, want %d", len(kept), InboxMaxNotesPerSess)
	}
	var events int
	_ = r.store.db.QueryRow(`SELECT count(*) FROM inbox_question_events WHERE question_id IN (?,?)`, ids[0], ids[7]).Scan(&events)
	if events != 0 {
		t.Fatalf("%d steps of removed questions were left behind", events)
	}
	// Another agent's questions are not counted against this one.
	if res := r.ask("ses_b", ask("k", "Move?")); !r.stored(res.ID).Open() || len(kept) != InboxMaxNotesPerSess {
		t.Fatal("another agent's question evicted one of this agent's")
	}

	now := time.Now().UTC()
	age := func(id string, asked, closed time.Duration) {
		t.Helper()
		var closedAt any
		if closed > 0 {
			closedAt = ts(now.Add(-closed))
		}
		if _, err := r.store.db.Exec(`UPDATE inbox_questions SET created_at=?, closed_at=? WHERE id=?`, ts(now.Add(-asked)), closedAt, id); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	age(ids[1], 29*day, 0)     // open, asked 29 days ago: kept
	age(ids[2], 31*day, 0)     // open, asked 31 days ago: gone, and the agent is not told
	age(ids[3], 10*day, 8*day) // closed 8 days ago: gone
	age(ids[4], 10*day, 6*day) // closed 6 days ago: kept
	pruned, err := r.store.PruneQuestions(r.ctx, InboxNoteTTL, InboxReadTTL, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(pruned); len(pruned) != 2 || !strings.Contains(got, ids[2]) || !strings.Contains(got, ids[3]) {
		t.Fatalf("pruned %v, want %s and %s", pruned, ids[2], ids[3])
	}
}

// Deleting a session takes its questions and their history with it.
func TestQuestionsGoWithTheirSession(t *testing.T) {
	r := newQuestionRig(t)
	mine := r.ask("ses_a", ask("cert", "Renew the certificate early?"))
	theirs := r.ask("ses_b", ask("cert", "Renew the certificate early?"))
	ids, err := r.store.SessionQuestionIDs(r.ctx, "ses_a")
	if err != nil || len(ids) != 1 || ids[0] != mine.ID {
		t.Fatalf("session questions: %v, %v", ids, err)
	}
	if _, err := r.store.Commit(r.ctx, Write{Changes: []any{Removed{SessionID: "ses_a"}}}); err != nil {
		t.Fatal(err)
	}
	if q, _ := r.store.Question(r.ctx, mine.ID); q != nil {
		t.Fatalf("the deleted agent's question is still kept: %+v", q)
	}
	if got := r.steps(mine.ID); len(got) != 0 {
		t.Fatalf("its history is still kept: %v", got)
	}
	if got := r.steps(theirs.ID); len(got) != 2 || !r.stored(theirs.ID).Open() {
		t.Fatalf("another agent's question went too: %v", got)
	}
}

// The methods are routed, and the two that file and withdraw refuse a caller the scope table
// lets through.
func TestQuestionMethodsAreRouted(t *testing.T) {
	r := newQuestionRig(t)
	router := rpc.NewRouter()
	r.svc.Register(router)
	call := func(method string, caller rpc.Caller, params string) (any, error) {
		t.Helper()
		h, _, ok := router.Lookup(method)
		if !ok {
			t.Fatalf("%s is not routed", method)
		}
		return h(&rpc.Call{Ctx: r.ctx, Method: method, Params: []byte(params), Caller: caller})
	}
	browser := rpc.Caller{Scopes: []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeAdmin}}
	_, err := call(wire.MethodQuestionsAsk, browser, `{"key":"k","title":"Move?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`)
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != 403 {
		t.Fatalf("a browser asking: %v", err)
	}
	res, err := call(wire.MethodQuestionsAsk, from("ses_a"), `{"key":"k","title":"Move?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	id := res.(wire.QuestionsAskResult).ID
	// No params at all lists the open ones.
	list, err := call(wire.MethodQuestionsList, browser, ``)
	if err != nil || len(list.(wire.QuestionsListResult).Questions) != 1 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	read, err := call(wire.MethodQuestionsRead, browser, `{"id":"`+id+`"}`)
	if err != nil || read.(wire.Question).ID != id {
		t.Fatalf("read: %+v, %v", read, err)
	}
	if _, err := call(wire.MethodQuestionsRead, browser, `{"id":"qst_none"}`); !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("no such question: %v", err)
	}
	if _, err := call(wire.MethodQuestionsWithdraw, from("ses_a"), `{"id":"`+id+`"}`); err != nil {
		t.Fatal(err)
	}
	// What a grant and another machine may reach.
	for _, m := range []string{wire.MethodQuestionsList, wire.MethodQuestionsRead} {
		if !peer.GrantMethods[m] || !peer.SiblingView[m] || peer.ScopeFor(m) != peer.ScopeView {
			t.Errorf("%s must be readable by the MCP key and the owner's other machines with view", m)
		}
	}
	for _, m := range []string{wire.MethodQuestionsAsk, wire.MethodQuestionsWithdraw} {
		if peer.GrantMethods[m] || !peer.SiblingNever[m] {
			t.Errorf("%s must stay with the asking agent on its own machine", m)
		}
	}
}
