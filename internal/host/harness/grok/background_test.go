//go:build unix

package grok

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// through reads events up to and including the first that stop accepts.
func through(t *testing.T, rt session.Runtime, stop func(session.AdapterEvent) bool) []session.AdapterEvent {
	t.Helper()
	var events []session.AdapterEvent
	for {
		e := harnesstest.Next(t, rt)
		if events = append(events, e); stop(e) {
			return events
		}
		if e.Kind == session.EventExit {
			t.Fatalf("exited first: %+v", events)
		}
	}
}

func turnEnd(e session.AdapterEvent) bool { return e.Kind == session.EventTurnEnded }

// tasksIn is each list of background tasks in events, as "kind id title, …".
func tasksIn(events []session.AdapterEvent) (lists []string) {
	for _, e := range events {
		if e.Kind != session.EventTasks {
			continue
		}
		var names []string
		for _, task := range e.Tasks {
			if !task.CanStop || task.Key == "" || task.StartedAt == nil {
				panic(fmt.Sprintf("task: %+v", task))
			}
			names = append(names, task.Kind+" "+task.ID+" "+task.Title)
		}
		lists = append(lists, strings.Join(names, ", "))
	}
	return lists
}

const taskKey = "call-14aff42a-3b8b-4cd4-9389-124884014e4d-20%0Afc_0e972f39-3624-9415-8185-d44455b075220_0"

// A command in the background is a task of the session from the moment Grok says so until it
// says how it ended, with what it printed. The turn Grok then starts by itself is shown as one.
func TestBackgroundCommand(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
	first := harnesstest.Turn(t, rt, "bg")
	if _, last := items(first); !strings.HasPrefix(last[taskKey], `command completed {"background":true,"command":"sleep 20; echo late"`) {
		t.Fatalf("command: %s", last[taskKey])
	}
	if got := tasksIn(first); !slices.Equal(got, []string{"command " + taskKey + " Wait"}) {
		t.Fatalf("tasks: %q", got)
	}
	after := through(t, rt, turnEnd)
	var output, ends, kinds []string
	for _, e := range after {
		switch e.Kind {
		case session.EventTaskOutput:
			if !e.TaskOutput.Replace || e.TaskOutput.ID != taskKey {
				t.Fatalf("output: %+v", e.TaskOutput)
			}
			output = append(output, e.TaskOutput.Text)
		case session.EventTaskEnded:
			ends = append(ends, fmt.Sprintf("%s %s %d %s", e.TaskEnd.Key, e.TaskEnd.Status, *e.TaskEnd.ExitCode, e.TaskEnd.EndedAt.Format("15:04:05")))
		}
		if e.Kind != session.EventItem {
			kinds = append(kinds, e.Kind)
		}
	}
	if output[len(output)-1] != "early\nlate\n" || !slices.Equal(ends, []string{taskKey + " completed 0 17:28:30"}) {
		t.Fatalf("output %q, ends %q", output, ends)
	}
	// The task is over before the turn it wakes begins.
	if got := strings.Join(slices.Compact(kinds), " "); got != "task.output tasks task.ended tasks turn.started turn.ended" {
		t.Fatalf("order: %s", got)
	}
	if got := tasksIn(after); got[len(got)-1] != "" {
		t.Fatalf("still listed: %q", got)
	}
	order, last := items(after)
	if e := end(t, after); e.Status != session.TurnCompleted || e.Usage == nil || *e.Usage != used || harnesstest.Said(after) != "late" ||
		len(order) != 1 || !strings.HasPrefix(last[order[0]], `tool completed {"input":{"target_file"`) {
		t.Fatalf("wake turn: %+v %+v, said %q, items %q", e, e.Usage, harnesstest.Said(after), last)
	}
	if got := report(t, rt); !strings.Contains(got, "mode=default") {
		t.Fatalf("the session did not go on: %s", got)
	}
}

// How a turn Grok starts by itself goes: several in a row, one that fails, one that says
// nothing, one the person stops, and one the process dies in.
func TestWakeTurns(t *testing.T) {
	start := func(t *testing.T, word string) session.Runtime {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
		harnesstest.Turn(t, rt, word)
		through(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTurnStarted })
		return rt
	}
	t.Run("two in a row", func(t *testing.T) {
		rt := start(t, "bg-two")
		ended(t, rt, false, session.TurnCompleted, "first")
		second := through(t, rt, turnEnd)
		if e := end(t, second); e.Status != session.TurnCompleted || harnesstest.Said(second) != "second" {
			t.Fatalf("second: %+v, said %q", e, harnesstest.Said(second))
		}
		// The second command failed, and was over before its turn.
		for _, e := range second {
			if e.Kind == session.EventTaskEnded && (e.TaskEnd.Status != session.TaskFailed || *e.TaskEnd.ExitCode != 2) {
				t.Fatalf("task: %+v", e.TaskEnd)
			}
		}
	})
	t.Run("fails", func(t *testing.T) {
		rt := start(t, "bg-fail")
		e := ended(t, rt, false, session.TurnFailed, "fail")
		if e.Failure == nil || e.Failure.Class != "transport" || e.Usage == nil || *e.Usage != used {
			t.Fatalf("turn: %+v %+v %+v", e, e.Failure, e.Usage)
		}
	})
	t.Run("says nothing", func(t *testing.T) {
		rt := start(t, "bg-silent")
		ended(t, rt, false, session.TurnCompleted, "")
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	t.Run("is stopped", func(t *testing.T) {
		rt := start(t, "bg-linger")
		if err := rt.StartTurn(session.TurnInput{Text: "report"}); err == nil {
			t.Fatal("a prompt was sent into Grok's own turn")
		}
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		ended(t, rt, false, session.TurnInterrupted, "linger")
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	t.Run("the process exits", func(t *testing.T) {
		rt := start(t, "bg-die")
		e := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventExit })
		if e.Status != session.TurnFailed || e.Failure == nil {
			t.Fatalf("exit: %+v", e)
		}
	})
}

// A turn Grok starts for background work as the person's prompt is on its way runs first, in
// the person's turn, which says where it ended. A sub-agent's session that names no call of this
// session's stays out, and its question is answered for it (the stand-in checks how).
func TestWakeTurnInsideAPrompt(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	events := harnesstest.Turn(t, rt, "wake")
	_, last := items(events)
	var notices []string
	for _, item := range last {
		if strings.HasPrefix(item, "notice") {
			notices = append(notices, item)
		}
	}
	want := `notice completed {"level":"info","text":"Grok first followed up on background work that finished. This turn's message is next."}`
	if harnesstest.Said(events) != "the wake turn's textthe person's turn" || !slices.Equal(notices, []string{want}) {
		t.Fatalf("said %q, notices %q", harnesstest.Said(events), notices)
	}
	e := end(t, events)
	if e.Status != session.TurnCompleted || e.Usage == nil || e.Usage.Output != 2*used.Output {
		t.Fatalf("turn: %+v %+v", e, e.Usage)
	}
	for _, e := range events {
		if e.Request != nil || e.Kind == session.EventRequestClosed || e.Kind == session.EventTasks {
			t.Fatalf("something of another session's reached the person: %+v", e)
		}
	}
}

const (
	agentKey = "call-14aff42a-3b8b-4cd4-9389-124884014e4d-22%0Afc_0e972f39-3624-9415-8185-d44455b075222_0"
	childKey = "call-14aff42a-3b8b-4cd4-9389-124884014e4d-31%0Afc_0e972f39-3624-9415-8185-d44455b075231_0"
)

// nested is the last state of each item under the sub-agent's, as "type status", in order.
func nested(t *testing.T, events []session.AdapterEvent) (kinds []string, card string) {
	t.Helper()
	seen := map[string]int{}
	for _, e := range events {
		switch {
		case e.Item == nil:
		case e.Item.Key == agentKey:
			if e.Item.Type != "subagent" || e.Item.ParentKey != "" {
				t.Fatalf("card: %+v", e.Item)
			}
			card = e.Item.Status + " " + string(e.Item.Body)
		case e.Item.ParentKey == agentKey:
			i, ok := seen[e.Item.Key]
			if !ok {
				i = len(kinds)
				seen[e.Item.Key], kinds = i, append(kinds, "")
			}
			kinds[i] = e.Item.Type + " " + e.Item.Status
		}
	}
	return kinds, card
}

// own is the text in events that is not under another item: what the session itself said.
func own(events []session.AdapterEvent) string {
	var top []session.AdapterEvent
	for _, e := range events {
		if e.Item != nil && e.Item.ParentKey == "" {
			top = append(top, e)
		}
	}
	return harnesstest.Said(top)
}

func TestSubagent(t *testing.T) {
	work := []string{"reasoning completed", "assistant_message completed", "command completed", "assistant_message completed"}
	t.Run("in the foreground", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
		events := harnesstest.Turn(t, rt, "sub")
		kinds, card := nested(t, events)
		want := `completed {"agentId":"sa1","agentType":"general-purpose","background":false,"childSessionId":null,"lastTool":"Run Command","model":"grok-4.7-high","prompt":"count the lines of a","result":"3 lines","title":"counter","toolCount":1,"turnCount":1}`
		if !slices.Equal(kinds, work) || card != want {
			t.Fatalf("nested %q\ncard %s", kinds, card)
		}
		// Only what the session itself said is the turn's own text, and nothing was left running.
		if got := tasksIn(events); own(events) != "The file has 3 lines." || len(got) != 0 {
			t.Fatalf("said %q, tasks %q", own(events), got)
		}
	})
	// It outlives the call and the turn: a background task until Grok says it finished, its
	// work still put under its item, and then a turn Grok starts to say so.
	t.Run("in the background", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
		first := harnesstest.Turn(t, rt, "sub-bg")
		if _, card := nested(t, first); !strings.HasPrefix(card, `running {"agentId":"sa1","agentType":"general-purpose","background":true,`) {
			t.Fatalf("card: %s", card)
		}
		if got := tasksIn(first); !slices.Equal(got, []string{"subagent sa1 counter"}) {
			t.Fatalf("tasks: %q", got)
		}
		after := through(t, rt, turnEnd)
		kinds, card := nested(t, after)
		if !slices.Equal(kinds, work) || !strings.HasPrefix(card, `completed {"agentId":"sa1",`) || !strings.Contains(card, `"result":"3 lines"`) {
			t.Fatalf("nested %q\ncard %s", kinds, card)
		}
		if got := tasksIn(after); got[len(got)-1] != "" {
			t.Fatalf("still listed: %q", got)
		}
		if e := end(t, after); e.Status != session.TurnCompleted || own(after) != "CHILD SAID 3 lines" {
			t.Fatalf("wake turn: %+v, said %s", e, own(after))
		}
	})
	// Its approval is shown under its item with no turn open, and saying no ends only it.
	for _, tc := range []struct{ decision, sent, card string }{
		{"accept", `"optionId":"allow-once"`, "completed"},
		{"decline", `"optionId":"reject-once"`, "failed"},
	} {
		t.Run("asks and is told "+tc.decision, func(t *testing.T) {
			a := fixture(t)
			w := tap(a)
			rt := connect(t, a, session.Session{Mode: session.ModeAsk})
			harnesstest.Turn(t, rt, "sub-bg-ask")
			r := through(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventRequestOpened })
			open := r[len(r)-1].Request
			if open.ParentKey != agentKey || open.Kind != "command" || open.Title != "Execute `wc -l a`" {
				t.Fatalf("request: %+v", open)
			}
			if err := rt.Answer(open.Key, session.Answer{Decision: tc.decision}); err != nil {
				t.Fatal(err)
			}
			rest := through(t, rt, func(e session.AdapterEvent) bool {
				return e.Item != nil && e.Item.Key == agentKey && e.Item.Status != session.ItemRunning
			})
			if _, card := nested(t, rest); !strings.HasPrefix(card, tc.card) || !strings.Contains(w.answer(t, "12"), tc.sent) {
				t.Fatalf("card %s, answer %s", card, w.answer(t, "12"))
			}
		})
	}
	// A turn's end leaves the approval of a sub-agent in the background open; the sub-agent's
	// end closes it.
	t.Run("asks and is stopped", func(t *testing.T) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeAsk})
		harnesstest.Turn(t, rt, "sub-bg-ask")
		through(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventRequestOpened })
		for _, e := range harnesstest.Turn(t, rt, "report") {
			if e.Kind == session.EventRequestClosed {
				t.Fatalf("closed by another turn's end: %+v", e)
			}
		}
		if err := rt.StopTask("sa1"); err != nil {
			t.Fatal(err)
		}
		events := through(t, rt, turnEnd)
		closed := false
		for _, e := range events {
			closed = closed || (e.Kind == session.EventRequestClosed && e.Outcome == session.RequestCancelled)
		}
		kinds, card := nested(t, events)
		if !closed || !strings.HasPrefix(card, "interrupted ") || !strings.Contains(card, `"result":"Subagent was cancelled"`) || !slices.Contains(kinds, "command failed") {
			t.Fatalf("closed %v, card %s, nested %q", closed, card, kinds)
		}
		if got := w.answer(t, "12"); !strings.Contains(got, `"cancelled"`) || len(w.with(`"_x.ai/subagent/cancel"`)) != 1 || harnesstest.Said(events) != "NOTED" {
			t.Fatalf("answer %s, said %q", got, harnesstest.Said(events))
		}
	})
	// Stopped in the foreground, Grok says nothing more of it: it is closed with its turn.
	t.Run("its turn is stopped", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
		if err := rt.StartTurn(session.TurnInput{Text: "sub-cut"}); err != nil {
			t.Fatal(err)
		}
		harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Key == childKey })
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		events := through(t, rt, turnEnd)
		kinds, card := nested(t, events)
		if !strings.HasPrefix(card, "interrupted ") || !slices.Equal(kinds, []string{"command interrupted"}) || len(tasksIn(events)) != 0 {
			t.Fatalf("card %s, nested %q", card, kinds)
		}
	})
}

func TestStopTask(t *testing.T) {
	a := fixture(t)
	w := tap(a)
	rt := connect(t, a, session.Session{Mode: session.ModeFullAccess})
	harnesstest.Turn(t, rt, "bg-keep")
	if err := rt.StopTask("nothing"); err == nil {
		t.Fatal("stopped a task that is not there")
	}
	if err := rt.StopTask(taskKey); err != nil {
		t.Fatal(err)
	}
	events := through(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTasks })
	var stopped bool
	for _, e := range events {
		stopped = stopped || (e.Kind == session.EventTaskEnded && e.TaskEnd.Status == session.TaskStopped && e.TaskEnd.ExitCode == nil)
	}
	// Grok takes the id it gave, line break and all.
	sent := w.with(`"_x.ai/task/kill"`)
	if !stopped || len(events[len(events)-1].Tasks) != 0 || len(sent) != 1 || !strings.Contains(sent[0], `-20\nfc_`) {
		t.Fatalf("stopped %v, sent %q, events %+v", stopped, sent, events)
	}
	if err := rt.StopTask(taskKey); err == nil {
		t.Fatal("stopped it twice")
	}
	// No turn follows a kill.
	if got := report(t, rt); !strings.Contains(got, "mode=default") {
		t.Fatalf("the session did not go on: %s", got)
	}
}

func TestCompactionAndRetry(t *testing.T) {
	last := func(events []session.AdapterEvent, kind string) (string, int) {
		keys, state := map[string]bool{}, ""
		for _, e := range events {
			if e.Item != nil && e.Item.Type == kind {
				keys[e.Item.Key], state = true, e.Item.Status+" "+string(e.Item.Body)
			}
		}
		return state, len(keys)
	}
	for _, tc := range []struct{ word, kind, want string }{
		{"/compact", "compaction", `completed {"after":9000,"before":30531}`},
		{"compact-cut", "compaction", `interrupted {}`},
		{"retry-ok", "notice", `completed {"level":"info","text":"Grok reached its model again after 2 more tries."}`},
		{"retry-cut", "notice", `interrupted {"level":"warning","text":"Grok could not reach its model in 1 more tries."}`},
		{"fail-net", "notice", `failed {"level":"warning","text":"Grok could not reach its model in 2 more tries."}`},
	} {
		t.Run(tc.word, func(t *testing.T) {
			rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
			if err := rt.StartTurn(session.TurnInput{Text: tc.word}); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(tc.word, "-cut") {
				harnesstest.Until(t, rt, func(e session.AdapterEvent) bool {
					return e.Item != nil && e.Item.Type == tc.kind && e.Item.Status == session.ItemRunning
				})
				if err := rt.Interrupt(); err != nil {
					t.Fatal(err)
				}
			}
			events := through(t, rt, turnEnd)
			if got, n := last(events, tc.kind); got != tc.want || n != 1 {
				t.Fatalf("%d items, the last %s", n, got)
			}
			if tc.word == "/compact" {
				var usage *session.ContextUsage
				for _, e := range events {
					usage = cmp.Or(e.ContextUsage, usage)
				}
				if usage == nil || usage.Used != 26488 {
					t.Fatalf("context: %+v", usage)
				}
			}
		})
	}
}

func TestFork(t *testing.T) {
	a := fixture(t)
	w := tap(a)
	source := "9d0b2a51-6f0e-4c58-9a35-0c1f6f1a7e10"
	rt, err := a.Open(t.Context(), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk, RequireResume: true, ForkedFrom: &session.ForkedFrom{NativeID: source}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil || *e.NativeSessionID != "c0ffee00-6f0e-4c58-9a35-0c1f6f1a7e10" {
		t.Fatalf("identity: %+v", e)
	}
	var resumed struct{ Params struct{ SessionID string } }
	if sent := w.with(`"session/resume"`); len(sent) != 1 || json.Unmarshal([]byte(sent[0]), &resumed) != nil || resumed.Params.SessionID != "c0ffee00-6f0e-4c58-9a35-0c1f6f1a7e10" {
		t.Fatalf("resumed: %q", sent)
	}
	if got := report(t, rt); !strings.Contains(got, "mode=default") {
		t.Fatalf("the fork did not take a turn: %s", got)
	}
	for name, from := range map[string]*session.ForkedFrom{
		"at a turn":        {NativeID: source, NativeTurnID: "3"},
		"of nothing":       {},
		"of one long gone": {NativeID: "gone"},
	} {
		if _, err := a.Open(t.Context(), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk, ForkedFrom: from}); err == nil {
			t.Fatalf("forked %s", name)
		}
	}
	if (&Adapter{}).Capabilities().Fork != session.ForkLatest {
		t.Fatal("fork is not offered")
	}
}

// Grok folds what it noted into its memory between turns. A run that changed memory is one plain
// line; one with nothing to do is not shown; neither is anything Outpost has no control for.
func TestDreamIsOneNotice(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk}) // the fixture fails on an unknown shape
	var notices []string
	for _, word := range []string{"dream", "dream-idle", "report"} {
		if err := rt.StartTurn(session.TurnInput{Text: word}); err != nil {
			t.Fatal(err)
		}
		for _, e := range through(t, rt, turnEnd) { // with what came since the turn before

			if e.Item != nil && e.Item.Type == "notice" {
				notices = append(notices, e.Item.Status+" "+string(e.Item.Body))
			}
		}
	}
	if want := []string{`completed {"text":"Memory updated","tone":"muted"}`}; !slices.Equal(notices, want) {
		t.Fatalf("notices: %q", notices)
	}
}
