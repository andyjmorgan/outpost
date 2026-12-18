//go:build unix

package session

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/agentprompt"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const archiveDoc = agentprompt.Stable + agentprompt.Divider + "  Review the changes.\n"

func TestAgentWorkingFolder(t *testing.T) {
	r := newRig(t, true)
	r.svc.Folder = func(path string) (string, error) {
		if path == "/missing" {
			return "", errors.New("missing folder")
		}
		return path, nil
	}
	p := AgentSettings{Name: "Navi", Job: "Review", Harness: "fake"}
	save := func(cwd *string) (*Session, error) {
		p.Cwd = cwd
		return r.svc.SaveAgent(r.ctx, "navi", "/home", p, archiveDoc)
	}
	for _, bad := range []string{"relative", "/missing"} {
		if _, err := save(&bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	s, err := save(ptr("/work"))
	if err != nil || s.Cwd != "/work" {
		t.Fatalf("created: %+v %v", s, err)
	}
	p.Revision = s.Agent.Revision
	p.Job = "Review changes"
	s, err = save(nil)
	if err != nil || s.Cwd != "/work" {
		t.Fatalf("older editor changed folder: %+v %v", s, err)
	}
	if _, err := save(ptr("/new")); code(err) != "conflict" {
		t.Fatalf("stale edit: %v", err)
	}
	p.Revision = s.Agent.Revision
	r.must(r.cmd("navi", "turn.send", map[string]any{"text": "start"}))
	rt := r.untilCalls(1)
	if rt.session.Cwd != "/work" {
		t.Fatal("wrong runtime folder")
	}
	if _, err := save(ptr("")); code(err) != "conflict" {
		t.Fatalf("folder changed mid-turn: %v", err)
	}
	if _, _, err := r.svc.BackupAgent(r.ctx, "navi", ""); code(err) != "conflict" {
		t.Fatalf("busy backup: %v", err)
	}
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "message", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]string{"text": "ready"})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until("navi", "idle", func(s *Session) bool { return s.Status == StatusIdle })
	s, err = save(ptr(""))
	if err != nil || s.Cwd != "/home" || s.NativeID != nil || s.Agent.HistoryThrough != 1 {
		t.Fatalf("reset: %+v %v", s, err)
	}
	r.must(r.cmd("navi", "turn.send", map[string]any{"text": "again"}))
	ready := make(chan struct{})
	r.svc.session("navi").effects.push(func() { close(ready) })
	<-ready
	next := r.fake.last()
	if next == rt || next.session.RequireResume || next.session.Cwd != "/home" {
		t.Fatal("old conversation was resumed")
	}
	if !slices.Equal(r.texts("navi"), []string{"start", "ready", "again"}) {
		t.Fatal("history lost")
	}
}

func TestAgentMoveKeepsHistoryAndGuardsTimers(t *testing.T) {
	a, b := newRig(t, true), newRig(t, true)
	srcTimers, dstTimers := timers{}, timers{}
	a.svc.ChangeWake, b.svc.ChangeWake = srcTimers.change, dstTimers.change
	const id = "agent_navi"
	s, err := a.svc.SaveAgent(a.ctx, id, "/home", AgentSettings{Name: "Navi", Job: "Review", Harness: "fake", Mode: ModeAsk, Cwd: ptr("/source")}, archiveDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.svc.setFavorite(a.ctx, id, "add"); err != nil {
		t.Fatal(err)
	}
	a.must(a.cmd(id, "turn.send", map[string]any{"text": "welcome"}))
	rt := a.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-source")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "native-request", Kind: "command", Title: "Run ls", Options: []Option{{Decision: "accept", Label: "Allow"}}}}
	waiting := a.until(id, "request", func(s *Session) bool { return s.PendingRequest != nil })
	a.must(a.cmd(id, "request.answer", map[string]any{"requestId": waiting.PendingRequest.ID, "decision": "accept"}))
	a.untilCalls(2)
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "native-answer", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]string{"text": "hello"})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	a.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	if _, _, err := a.svc.BackupAgent(a.ctx, id, "stale"); code(err) != "conflict" {
		t.Fatal("stale backup allowed")
	}
	_, old, err := a.svc.BackupAgent(a.ctx, id, s.Agent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().UTC().Add(2 * time.Hour)
	wake, err := a.svc.AddWake(a.ctx, id, due, "check back", "source-caller")
	if err != nil {
		t.Fatal(err)
	}
	token := a.tokenOf(wake.ID)
	if _, err := a.svc.schedule(a.ctx, id, &scheduleEdit{Schedule: &AgentSchedule{Kind: "interval", At: ts(due), Hours: 3, Task: "weekly checks"}}, ""); err != nil {
		t.Fatal(err)
	}
	a.must(a.cmd(id, "session.remind", map[string]any{"at": ts(due)}))
	removed := false
	finish := func(snapshot string) error {
		return a.svc.FinishMove(a.ctx, id, snapshot, func() error { removed = true; return nil }, func(string) error { return nil })
	}
	if err := finish(old); code(err) != "conflict" || removed {
		t.Fatalf("changed source deleted: %v", err)
	}
	raw, snapshot, err := a.svc.BackupAgent(a.ctx, id, s.Agent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"native-", "source-caller", token} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("private field %s in archive", secret)
		}
	}
	var ar AgentArchive
	if err := json.Unmarshal(raw, &ar); err != nil {
		t.Fatal(err)
	}
	if len(ar.Requests) != 1 || ar.Requests[0].Status != RequestResolved || ar.Prompt != "  Review the changes.\n" {
		t.Fatalf("bad backup: %s", raw)
	}
	ar.Profile.Cwd = ptr("/target")
	restore := func() (*Session, error) { return b.svc.RestoreAgent(b.ctx, &ar, "/home2", archiveDoc, "imported") }
	saved, err := restore()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Agent.PendingTimers || len(dstTimers) != 0 || saved.Agent.FavoritedAt == nil || saved.Agent.Revision == s.Agent.Revision || saved.Cwd != "/target" || !slices.Equal(a.texts(id), b.texts(id)) {
		t.Fatalf("bad copy %+v", saved)
	}
	if _, err := restore(); code(err) != "conflict" {
		t.Fatalf("overwrite: %v", err)
	}
	if err := finish(snapshot); err != nil || !removed || len(srcTimers) != 0 {
		t.Fatalf("move: %v timers %v", err, srcTimers)
	}
	if gone, err := a.store.Session(a.ctx, id); err != nil || gone != nil {
		t.Fatal("source still present")
	}
	if err := b.svc.ApplyAgentTimers(b.ctx, id, "stale", false); code(err) != "conflict" || len(dstTimers) != 0 {
		t.Fatal("stale activation")
	}
	for range 2 {
		if err := b.svc.ApplyAgentTimers(b.ctx, id, saved.Agent.Revision, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(dstTimers) != 3 || !dstTimers[token].IsZero() {
		t.Fatalf("destination registrations %v", dstTimers)
	}
	wakes, err := b.store.wakes(b.ctx, id)
	if err != nil || len(wakes) != 1 || wakes[0].Message != "check back" || wakes[0].ID == wake.ID {
		t.Fatalf("wakes: %v %v", wakes, err)
	}
	b.must(b.cmd(id, "turn.send", map[string]any{"text": "continue"}))
	target := b.untilCalls(1)
	if target.session.RequireResume || target.session.NativeID != nil || !strings.Contains(target.session.Instructions, "session_read") {
		t.Fatal("expected a fresh CLI with access to previous history")
	}
}

func TestAgentArchiveRejectsForeignRows(t *testing.T) {
	r := newRig(t, true)
	existing := r.start("private")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(existing, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	items, _ := r.store.Items(r.ctx, existing, 0, -1)
	ar := AgentArchive{Version: 1, ID: "target", CreatedAt: time.Now(), Profile: AgentSettings{Harness: "fake", Name: "Navi", Job: "Review", Mode: ModeAsk},
		Turns: []*Turn{{ID: "turn", SessionID: "target", Ordinal: 1, Status: TurnCompleted}},
		Items: []*Item{{ID: "card", SessionID: "target", Ordinal: 1, TurnID: "turn", Type: "request", Status: ItemCompleted, Body: body(map[string]string{"requestId": "other"})}}}
	reject := func() {
		t.Helper()
		if _, err := r.svc.RestoreAgent(r.ctx, &ar, "/home", archiveDoc, "imported"); err == nil {
			t.Fatal("accepted invalid import")
		}
		if s, err := r.store.Session(r.ctx, "target"); err != nil || s != nil {
			t.Fatalf("partial import: %+v %v", s, err)
		}
	}
	reject()
	ar.Items[0].Type = "assistant_message"
	ar.Items[0].ID = items[0].ID
	reject()
	if !slices.Equal(r.texts(existing), []string{"private"}) {
		t.Fatal("replaced existing history")
	}
}

func TestAgentTimerImportCanRetryOrDiscard(t *testing.T) {
	for _, discard := range []bool{false, true} {
		r := newRig(t, true)
		tm := timers{}
		now := time.Now().UTC()
		ar := AgentArchive{Version: 1, ID: "target", CreatedAt: now, Profile: AgentSettings{Harness: "fake", Name: "Navi", Job: "Review", Mode: ModeAsk},
			Timers: agentTimers{Schedule: &AgentSchedule{Paused: true, Kind: "daily", Time: "09:00", Zone: "UTC"},
				Wakes: []Wake{{At: now.Add(-time.Hour)}, {At: now.Add(time.Hour)}, {At: now.Add(2 * time.Hour)}}}}
		if _, err := r.svc.RestoreAgent(r.ctx, &ar, "/home", archiveDoc, "new"); err != nil {
			t.Fatal(err)
		}
		r.svc.ChangeWake = func(ctx context.Context, token string, at *time.Time) error {
			if at != nil && len(tm) == 1 {
				return errors.New("scheduler down")
			}
			return tm.change(ctx, token, at)
		}
		if err := r.svc.ApplyAgentTimers(r.ctx, "target", "new", false); err == nil || len(tm) != 0 {
			t.Fatal("failed activation leaked timers")
		}
		r.svc.ChangeWake = tm.change
		if err := r.svc.ApplyAgentTimers(r.ctx, "target", "new", discard); err != nil {
			t.Fatal(err)
		}
		state, err := r.svc.schedule(r.ctx, "target", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if discard {
			if len(tm) != 0 || state.Schedule != nil || len(state.Wakes) != 0 {
				t.Fatal("discarded timers survived")
			}
		} else if len(tm) != 2 || len(state.Wakes) != 2 || state.Schedule == nil || !state.Schedule.Paused || state.NextAt != nil {
			t.Fatalf("restored paused or past timers: %+v", state)
		}
	}
}

// A backup carries the agent's questions and their history, so a restored or moved agent still
// has what it asked, and the source keeps none.
func TestAgentBackupCarriesItsQuestions(t *testing.T) {
	a, b := newRig(t, true), newRig(t, true)
	const id = "agent_navi"
	s, err := a.svc.SaveAgent(a.ctx, id, "/home", AgentSettings{Name: "Navi", Job: "Review", Harness: "fake", Mode: ModeAsk}, archiveDoc)
	if err != nil {
		t.Fatal(err)
	}
	p := ask("evals-4bit", "Move nightly evals to the 4-bit build?")
	p.Resume = wire.Ptr("If switch: flip the job.")
	open, err := a.svc.AskQuestion(a.ctx, from(id), p)
	if err != nil {
		t.Fatal(err)
	}
	closed, err := a.svc.AskQuestion(a.ctx, from(id), ask("cert", "Renew the certificate early?"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.WithdrawQuestion(a.ctx, from(id), &wire.QuestionsWithdrawParams{ID: &closed.ID}); err != nil {
		t.Fatal(err)
	}
	raw, snapshot, err := a.svc.BackupAgent(a.ctx, id, s.Agent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	var ar AgentArchive
	if err := json.Unmarshal(raw, &ar); err != nil {
		t.Fatal(err)
	}
	if len(ar.Questions) != 2 || ar.Questions[0].ID != open.ID || len(ar.Questions[1].History) != 2 {
		t.Fatalf("questions in the backup: %+v", ar.Questions)
	}

	// A backup whose questions this machine could not have kept is refused whole.
	for name, tamper := range map[string]func(q []archivedQuestion){
		"two open under one key": func(q []archivedQuestion) { q[1].State, q[1].ClosedAt, q[1].Key = QuestionOpen, nil, q[0].Key },
		"one id twice":           func(q []archivedQuestion) { q[1].ID = q[0].ID },
		"an unknown state":       func(q []archivedQuestion) { q[0].State = "decided" },
		"one option":             func(q []archivedQuestion) { q[0].Options = q[0].Options[:1] },
		"a body over the limit":  func(q []archivedQuestion) { q[0].Body = strings.Repeat("x", InboxMaxNoteBodyBytes+1) },
		"a gap in the history":   func(q []archivedQuestion) { q[1].History[1].Seq = 5 },
		"an answer on an open question": func(q []archivedQuestion) {
			q[0].Resolution = &QuestionResolution{By: "user", At: time.Now()}
		},
		"an answer by nobody": func(q []archivedQuestion) {
			q[1].State, q[1].Resolution = QuestionAnswered, &QuestionResolution{By: "agent", At: time.Now()}
		},
	} {
		bad := ar
		bad.Questions = nil
		if err := json.Unmarshal(body(ar.Questions), &bad.Questions); err != nil {
			t.Fatal(err)
		}
		tamper(bad.Questions)
		if _, err := b.svc.RestoreAgent(b.ctx, &bad, "/home2", archiveDoc, "imported"); code(err) != "invalid" {
			t.Fatalf("%s: %v", name, err)
		}
	}

	if _, err := b.svc.RestoreAgent(b.ctx, &ar, "/home2", archiveDoc, "imported"); err != nil {
		t.Fatal(err)
	}
	got, err := b.store.Question(b.ctx, open.ID)
	if err != nil || got == nil || got.SessionID != id || !got.Open() || got.Resume != "If switch: flip the job." || got.Recommended != "switch" || len(got.Options) != 2 {
		t.Fatalf("restored question: %+v, %v", got, err)
	}
	if was, err := b.store.Question(b.ctx, closed.ID); err != nil || was == nil || was.State != QuestionWithdrawn || was.ClosedAt == nil {
		t.Fatalf("restored closed question: %+v, %v", was, err)
	}
	if steps, err := b.store.QuestionEvents(b.ctx, closed.ID); err != nil || len(steps) != 2 || steps[1].Type != "withdrawn" || steps[0].ActorName != "Navi" {
		t.Fatalf("restored history: %+v, %v", steps, err)
	}
	// An answered question travels with what was decided, and by whom.
	answered := ar
	answered.Questions = nil
	if err := json.Unmarshal(body(ar.Questions), &answered.Questions); err != nil {
		t.Fatal(err)
	}
	answered.Questions[1].State = QuestionAnswered
	answered.Questions[1].Resolution = &QuestionResolution{Option: &QuestionChoice{ID: "switch", Label: "Switch tonight"}, Text: "Tonight.", By: "delegate",
		Via: "Outpost MCP", ClientID: "key-mcp", At: time.Now().UTC().Truncate(time.Second)}
	c := newRig(t, true)
	if _, err := c.svc.RestoreAgent(c.ctx, &answered, "/home3", archiveDoc, "imported"); err != nil {
		t.Fatal(err)
	}
	if was, err := c.store.Question(c.ctx, closed.ID); err != nil || was == nil || was.State != QuestionAnswered || was.Resolution == nil ||
		*was.Resolution.Option != *answered.Questions[1].Resolution.Option || was.Resolution.Via != "Outpost MCP" || was.Resolution.By != "delegate" ||
		!was.Resolution.At.Equal(answered.Questions[1].Resolution.At) {
		t.Fatalf("restored answer: %+v, %v", was, err)
	}
	// It is the same question there: asking again under its key files no second one.
	if again, err := b.svc.AskQuestion(b.ctx, from(id), p); err != nil || again.Created || again.ID != open.ID {
		t.Fatalf("asking again after a restore: %+v, %v", again, err)
	}
	// Finishing the move leaves the source with none.
	if err := a.svc.FinishMove(a.ctx, id, snapshot, func() error { return nil }, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if left, _ := a.store.ListQuestions(a.ctx, false, ""); len(left) != 0 {
		t.Fatalf("the source kept %d questions", len(left))
	}
}
