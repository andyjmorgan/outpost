//go:build unix

package grok

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// written is what the adapter wrote to the CLI.
type written struct {
	mu    sync.Mutex
	lines []string
}

// tap records a's side of the wire.
func tap(a *Adapter) *written {
	w := &written{}
	a.OnWire = func(_, direction string, line []byte) {
		if direction == "out" {
			w.mu.Lock()
			w.lines = append(w.lines, string(line))
			w.mu.Unlock()
		}
	}
	return w
}

// with is the lines written that contain part.
func (w *written) with(part string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, l := range w.lines {
		if strings.Contains(l, part) {
			out = append(out, l)
		}
	}
	return out
}

// answer is the result the adapter gave the CLI's request id, which it must have given once.
func (w *written) answer(t *testing.T, id string) string {
	t.Helper()
	got := w.with(`{"id":` + id + `,"jsonrpc":"2.0","result":`)
	if len(got) != 1 {
		t.Fatalf("request %s was answered %d times: %q", id, len(got), got)
	}
	return strings.TrimSuffix(strings.TrimPrefix(got[0], `{"id":`+id+`,"jsonrpc":"2.0","result":`), "}")
}

// asked starts a turn with word and returns the request it opens.
func asked(t *testing.T, rt session.Runtime, word string) *session.RequestOpen {
	t.Helper()
	if err := rt.StartTurn(session.TurnInput{Text: word}); err != nil {
		t.Fatal(err)
	}
	return harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
}

func decisions(r *session.RequestOpen) string {
	var out []string
	for _, o := range r.Options {
		out = append(out, o.Decision)
	}
	return strings.Join(out, " ")
}

func TestQuestion(t *testing.T) {
	for _, tc := range []struct {
		name, word string
		answer     session.Answer
		want       string // what Grok is told
	}{
		{"one choice", "question", session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Blue"}}},
			`{"answers":{"Which colour?":"Blue"},"outcome":"accepted"}`},
		{"own words", "question", session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Mauve, typed by me"}}},
			`{"answers":{"Which colour?":"Mauve, typed by me"},"outcome":"accepted"}`},
		{"several questions", "questions", session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Apple", "also mango"}, "q1": {"Red"}}},
			`{"answers":{"Which colour?":"Red","Which fruits do you like?":["Apple","also mango"]},"outcome":"accepted"}`},
		{"one of several", "questions", session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Banana"}}},
			`{"answers":{"Which fruits do you like?":["Banana"]},"outcome":"accepted"}`},
		// Grok reads one answer for both, so the person is asked once.
		{"the same words twice", "questions-same", session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Blue"}, "q1": {"Red"}}},
			`{"answers":{"Which colour?":"Blue"},"outcome":"accepted"}`},
		{"skipped", "question", session.Answer{Decision: "decline"}, `{"outcome":"cancelled"}`},
		{"nothing given", "question", session.Answer{Decision: "accept"}, `{"outcome":"cancelled"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := fixture(t)
			w := tap(a)
			rt := connect(t, a, session.Session{Mode: session.ModeAsk})
			req := asked(t, rt, tc.word)
			if req.Kind != "question" || req.Title != "Grok has a question" || req.Answer != session.AnswerLive || decisions(req) != "accept decline" {
				t.Fatalf("request: %+v", req)
			}
			var got []string
			for _, q := range req.Questions {
				labels := ""
				for _, o := range q.Options {
					labels += " " + o.Label + "(" + o.Description + ")"
				}
				got = append(got, strings.Join([]string{q.ID, q.Text, map[bool]string{true: "many", false: "one"}[q.Multi], map[bool]string{true: "typed"}[q.FreeText]}, "|")+labels)
			}
			want := []string{"q0|Which fruits do you like?|many|typed Apple(Crisp) Banana()", "q1|Which colour?|one|typed Red() Blue()"}
			if tc.word != "questions" {
				want = []string{"q0|Which colour?|one|typed Red() Blue()"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("questions: %q", got)
			}
			if err := rt.Answer(req.Key, session.Answer{Decision: "maybe"}); err == nil {
				t.Fatal("took an answer that is not one")
			}
			if err := rt.Answer(req.Key, tc.answer); err != nil {
				t.Fatal(err)
			}
			if e := end(t, harnesstest.Rest(t, rt, false)); e.Status != session.TurnCompleted {
				t.Fatalf("turn: %+v", e)
			}
			if got := w.answer(t, "5"); got != tc.want {
				t.Fatalf("Grok was told %s", got)
			}
			if err := rt.Answer(req.Key, tc.answer); err == nil {
				t.Fatal("answered twice")
			}
		})
	}
}

func TestPlanApproval(t *testing.T) {
	plan := func(r *session.RequestOpen) string {
		var d struct{ Plan string }
		_ = json.Unmarshal(r.Detail, &d)
		return d.Plan
	}
	t.Run("revise, revise, approve", func(t *testing.T) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeAsk, Plan: true})
		req := asked(t, rt, "plan-exit")
		// The plan is shown without the front matter its file begins with.
		if req.Kind != "plan" || req.Title != "Approve the plan" || decisions(req) != "accept decline cancel" || plan(req) != "# Add multiply\n\nAdd `multiply(a, b)`." {
			t.Fatalf("request: %+v %s", req, req.Detail)
		}
		if err := rt.Answer(req.Key, session.Answer{Decision: "decline", Feedback: "Call it times"}); err != nil {
			t.Fatal(err)
		}
		// Grok keeps planning and presents the plan again, in the same turn.
		again := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		if again.Key == req.Key || !strings.Contains(plan(again), "`times(a, b)`") {
			t.Fatalf("second plan: %+v %s", again, again.Detail)
		}
		if err := rt.Answer(again.Key, session.Answer{Decision: "decline"}); err != nil {
			t.Fatal(err)
		}
		third := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		if err := rt.Answer(third.Key, session.Answer{Decision: "accept", Feedback: "not passed on"}); err != nil {
			t.Fatal(err)
		}
		events := harnesstest.Rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || harnesstest.Said(events) != "plan approved" {
			t.Fatalf("turn: %+v %q", e, harnesstest.Said(events))
		}
		for id, want := range map[string]string{"5": `{"feedback":"Call it times","outcome":"revise"}`, "6": `{"outcome":"revise"}`, "7": `{"outcome":"approved"}`} {
			if got := w.answer(t, id); got != want {
				t.Errorf("request %s: Grok was told %s", id, got)
			}
		}
		// Approved, Grok left plan mode by itself. The session is still set to plan, so the
		// next turn puts it back: once to enter it at the start, and once now.
		if got := report(t, rt); !strings.Contains(got, "mode=plan") || len(w.with(`"modeId":"plan"`)) != 2 {
			t.Fatalf("after an approved plan: %s, set %q", got, w.with("session/set_mode"))
		}
	})
	// Were Grok to present the plan again under the number the first had, the second showing
	// is still a request of its own: an answer meant for the first does not reach it.
	t.Run("the same number again", func(t *testing.T) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeAsk, Plan: true})
		req := asked(t, rt, "plan-same")
		if err := rt.Answer(req.Key, session.Answer{Decision: "decline"}); err != nil {
			t.Fatal(err)
		}
		again := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		if again.Key == req.Key || !strings.Contains(plan(again), "`times(a, b)`") {
			t.Fatalf("second plan: %+v %s", again, again.Detail)
		}
		if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err == nil || !strings.Contains(err.Error(), "no longer pending") {
			t.Fatalf("an answer to the first plan: %v", err)
		}
		if err := rt.Answer(again.Key, session.Answer{Decision: "accept"}); err != nil {
			t.Fatal(err)
		}
		events := harnesstest.Rest(t, rt, false)
		told := w.with(`{"id":5,"jsonrpc":"2.0","result":`)
		if e := end(t, events); e.Status != session.TurnCompleted || harnesstest.Said(events) != "plan approved" ||
			len(told) != 2 || !strings.Contains(told[0], "revise") || !strings.Contains(told[1], "approved") {
			t.Fatalf("turn: %+v %q, told %q", e, harnesstest.Said(events), told)
		}
	})
	t.Run("abandon", func(t *testing.T) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeAsk, Plan: true})
		req := asked(t, rt, "plan-exit")
		if err := rt.Answer(req.Key, session.Answer{Decision: "cancel"}); err != nil {
			t.Fatal(err)
		}
		events := harnesstest.Rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || harnesstest.Said(events) != "plan abandoned" || w.answer(t, "5") != `{"outcome":"abandoned"}` {
			t.Fatalf("turn: %+v %q, told %s", e, harnesstest.Said(events), w.answer(t, "5"))
		}
	})
	t.Run("no plan written", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk, Plan: true})
		req := asked(t, rt, "plan-leave")
		if req.Kind != "plan" || req.Title != "Leave plan mode?" || !strings.Contains(plan(req), "has not written a plan") {
			t.Fatalf("request: %+v %s", req, req.Detail)
		}
		if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err != nil {
			t.Fatal(err)
		}
		if e := end(t, harnesstest.Rest(t, rt, false)); e.Status != session.TurnCompleted {
			t.Fatalf("turn: %+v", e)
		}
	})
}

func TestElicitation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer session.Answer
		want   string
	}{
		// The form's own types go back: a whole number, and the value of the choice.
		{"accept", session.Answer{Decision: "accept", Answers: map[string][]string{"age": {"41"}, "colour": {"green"}}}, `{"content":{"age":41,"colour":"green"},"outcome":"accept"}`},
		{"decline", session.Answer{Decision: "decline"}, `{"outcome":"decline"}`},
		{"cancel", session.Answer{Decision: "cancel"}, `{"outcome":"cancel"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := fixture(t)
			w := tap(a)
			rt := connect(t, a, session.Session{Mode: session.ModeAsk})
			req := asked(t, rt, "elicit")
			var fields []string
			for _, q := range req.Questions {
				fields = append(fields, q.ID+"|"+q.Text+"|"+q.Input)
			}
			if req.Kind != "elicitation" || req.Title != "probe needs something" || string(req.Detail) != `{"message":"How old are you?","server":"probe"}` ||
				decisions(req) != "accept decline cancel" || !slices.Equal(fields, []string{"age|Age|integer", "colour|Colour|"}) {
				t.Fatalf("request: %+v %s %q", req, req.Detail, fields)
			}
			if err := rt.Answer(req.Key, tc.answer); err != nil {
				t.Fatal(err)
			}
			if e := end(t, harnesstest.Rest(t, rt, false)); e.Status != session.TurnCompleted || w.answer(t, "5") != tc.want {
				t.Fatalf("turn: %+v, Grok was told %s", e, w.answer(t, "5"))
			}
		})
	}
	// A link to open is not shown yet: cancelled at once, and the person is told.
	t.Run("link", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
		events := harnesstest.Turn(t, rt, "elicit-url")
		order, got := items(events)
		if len(order) != 1 || !strings.HasPrefix(got[order[0]], "notice completed ") || !strings.Contains(got[order[0]], "probe asked to open a link") || !strings.Contains(got[order[0]], `"level":"warning"`) {
			t.Fatalf("items: %v", got)
		}
		if e := end(t, events); e.Status != session.TurnCompleted || harnesstest.Said(events) != `elicit-url: {"outcome": "cancel"}` {
			t.Fatalf("turn: %+v %q", e, harnesstest.Said(events))
		}
	})
}

// A request still open when the person stops the turn is withdrawn: Grok is given the answer
// of someone who never saw it, the person's card closes, and an answer that comes later goes
// nowhere.
func TestInterruptClosesAnOpenRequest(t *testing.T) {
	for word, want := range map[string]string{"question": `{"outcome":"cancelled"}`, "plan-exit": `{"outcome":"abandoned"}`, "elicit": `{"outcome":"cancel"}`} {
		t.Run(word, func(t *testing.T) {
			a := fixture(t)
			w := tap(a)
			rt := connect(t, a, session.Session{Mode: session.ModeAsk, Plan: word == "plan-exit"})
			req := asked(t, rt, word)
			if err := rt.Interrupt(); err != nil {
				t.Fatal(err)
			}
			events := harnesstest.Rest(t, rt, false)
			closed := slices.ContainsFunc(events, func(e session.AdapterEvent) bool {
				return e.Kind == session.EventRequestClosed && e.RequestKey == req.Key && e.Outcome == session.RequestCancelled
			})
			if e := end(t, events); !closed || e.Status != session.TurnInterrupted {
				t.Fatalf("closed %v, turn %+v", closed, e)
			}
			if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err == nil {
				t.Fatal("a late answer was taken")
			}
			if got := w.answer(t, "5"); got != want {
				t.Fatalf("Grok was told %s", got)
			}
			if got := report(t, rt); !strings.Contains(got, "mode=") {
				t.Fatalf("the session did not go on: %s", got)
			}
		})
	}
}

// The CLI going away with a request open ends the session's process: the exit is what closes
// the request, and an answer that comes later is refused without being written anywhere.
func TestExitWithAnOpenRequest(t *testing.T) {
	a := fixture(t)
	w := tap(a)
	rt := connect(t, a, session.Session{Mode: session.ModeAsk})
	if err := rt.StartTurn(session.TurnInput{Text: "question-exit"}); err != nil {
		t.Fatal(err)
	}
	var req *session.RequestOpen
	for {
		e := harnesstest.Next(t, rt)
		if e.Request != nil {
			req = e.Request
		}
		if e.Kind == session.EventExit {
			if req == nil || e.Status != session.TurnFailed || e.Failure == nil || e.Failure.Class != "transport" {
				t.Fatalf("request %+v, exit %+v", req, e)
			}
			break
		}
	}
	<-rt.Done()
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Blue"}}}); err == nil || !strings.Contains(err.Error(), "no longer pending") {
		t.Fatalf("late answer: %v", err)
	}
	if got := w.with(`"result"`); len(got) != 0 {
		t.Fatalf("written after the exit: %q", got)
	}
}

// Grok may ask again after the person has stopped the turn and before it has wound it up: a
// plan it was told to revise, a question already on its way. Nobody is waiting for those, so
// each is answered at once as unseen and none is shown. Shown, it would hold Grok for ever.
func TestARequestAfterTheTurnIsStopped(t *testing.T) {
	a := fixture(t)
	w := tap(a)
	rt := connect(t, a, session.Session{Mode: session.ModeAsk})
	if err := rt.StartTurn(session.TurnInput{Text: "ask-late"}); err != nil {
		t.Fatal(err)
	}
	harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Type == "command" })
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	for _, e := range events {
		if e.Request != nil || e.Kind == session.EventRequestClosed || (e.Item != nil && e.Item.Type == "notice") {
			t.Fatalf("shown after the turn was stopped: %+v", e)
		}
	}
	if e := end(t, events); e.Status != session.TurnInterrupted {
		t.Fatalf("turn: %+v", e)
	}
	for id, want := range map[string]string{"8": `{"outcome":"abandoned"}`, "9": `{"outcome":"cancelled"}`, "10": `{"outcome":"cancel"}`, "11": `{"outcome":{"outcome":"cancelled"}}`} {
		if got := w.answer(t, id); got != want {
			t.Errorf("request %s: Grok was told %s", id, got)
		}
	}
	if got := report(t, rt); !strings.Contains(got, "mode=") {
		t.Fatalf("the session did not go on: %s", got)
	}
}

// used is the stand-in's usage for one turn, as a turn reports it.
var used = session.Usage{Input: 23046, Output: 239, CacheRead: 107520, CacheWrite: 1000, Reasoning: 88}

// held starts a turn that waits, and returns once it is running.
func held(t *testing.T, word string) (session.Runtime, *written) {
	t.Helper()
	a := fixture(t)
	w := tap(a)
	rt := connect(t, a, session.Session{Mode: session.ModeFullAccess})
	if err := rt.StartTurn(session.TurnInput{Text: word}); err != nil {
		t.Fatal(err)
	}
	harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Type == "command" })
	return rt, w
}

// send steers each of texts into the running turn, as messages m1, m2 and so on.
func send(t *testing.T, rt session.Runtime, texts ...string) {
	t.Helper()
	for i, text := range texts {
		if err := rt.Steer(session.TurnInput{MessageID: fmt.Sprintf("m%d", i+1), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
}

// ended reads to the end of the turn that is open, or of the one about to start, and checks how
// it ended: its status, what was said in it and the messages its end says Grok answers next.
func ended(t *testing.T, rt session.Runtime, start bool, status, said string, steered ...string) session.AdapterEvent {
	t.Helper()
	events := harnesstest.Rest(t, rt, start)
	e := end(t, events)
	if e.Status != status || harnesstest.Said(events) != said || !slices.Equal(e.Steered, steered) {
		t.Fatalf("turn: %+v, said %q, want %s %q then %v", e, harnesstest.Said(events), status, said, steered)
	}
	return e
}

func TestSteer(t *testing.T) {
	t.Run("into the turn", func(t *testing.T) {
		rt, w := held(t, "hold")
		send(t, rt, "more")
		ended(t, rt, false, session.TurnCompleted, "steered: more")
		if got := w.with("_x.ai/interject"); len(got) != 1 || !strings.Contains(got[0], `"method":"_x.ai/interject","params":{"sessionId":"9d0b2a51-6f0e-4c58-9a35-0c1f6f1a7e10","text":"more"}`) {
			t.Fatalf("sent %q", got)
		}
		// With the turn over there is nothing to steer into: the service makes it the next turn.
		err := rt.Steer(session.TurnInput{Text: "more", TurnsEnded: 1})
		if missed := (*session.TurnEndedError)(nil); !errors.As(err, &missed) || len(w.with("_x.ai/interject")) != 1 {
			t.Fatalf("steer after the turn: %v", err)
		}
	})
	// Grok's interject takes text only, so a message with a picture is handed back to be the
	// next turn, where its picture goes with it.
	t.Run("with an image", func(t *testing.T) {
		rt, w := held(t, "hold")
		png := filepath.Join(testdir.New(t), "pixel.png")
		if err := os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := rt.Steer(session.TurnInput{Text: "look", Images: []string{png}})
		if missed := (*session.TurnEndedError)(nil); !errors.As(err, &missed) || len(w.with("_x.ai/interject")) != 0 {
			t.Fatalf("steer: %v, sent %q", err, w.with("_x.ai/interject"))
		}
	})
}

// A message Grok does not read in the turn it was sent into is answered next, in a turn Grok
// starts by itself. The end of the turn before names the message, so the service gives it that
// turn and holds what else is waiting behind it.
func TestSteerAnsweredInATurnOfItsOwn(t *testing.T) {
	// Sent as the turn was stopping: Grok puts it in its queue.
	t.Run("queued as the turn stops", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		send(t, rt, "more")
		ended(t, rt, false, session.TurnCompleted, "too late for it", "m1")
		ended(t, rt, true, session.TurnCompleted, "late: more")
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	// Two queued: each is a turn of its own, and each turn's end names the one that is next.
	t.Run("two queued", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		send(t, rt, "and stay", "more")
		ended(t, rt, false, session.TurnCompleted, "too late for it", "m1")
		ended(t, rt, true, session.TurnCompleted, "late: and stay", "m2")
		ended(t, rt, true, session.TurnCompleted, "late: more")
	})
	// Two messages that say the same: the first was read in the turn and the second queued.
	// The queue gives only the words, so it is the order they were sent in that tells them apart.
	t.Run("the same words twice", func(t *testing.T) {
		rt, _ := held(t, "hold-twice")
		send(t, rt, "more", "more")
		ended(t, rt, false, session.TurnCompleted, "steered: moretoo late for it", "m2")
		ended(t, rt, true, session.TurnCompleted, "late: more")
	})
	// Stopping a turn does not empty Grok's queue: what is in it still runs.
	t.Run("queued, then the turn is stopped", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		send(t, rt, "stay")
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		ended(t, rt, false, session.TurnInterrupted, "", "m1")
		ended(t, rt, true, session.TurnCompleted, "late: stay")
	})
	// Sent as the turn ended at Grok's end, before this side knew: Grok has nothing running
	// when it takes the message, and starts a turn for it at once.
	t.Run("as the turn ends", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "more")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		ended(t, rt, true, session.TurnCompleted, "late: more")
	})
	// A turn of Grok's own that fails or finishes without a word is a turn all the same.
	t.Run("and it fails without a word", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "fail")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		e := ended(t, rt, true, session.TurnFailed, "")
		if e.Failure == nil || e.Failure.Class != "transport" || e.Failure.Message != "The model stopped answering." || e.Usage == nil || *e.Usage != used {
			t.Fatalf("turn: %+v %+v %+v", e, e.Failure, e.Usage)
		}
	})
	t.Run("and it says nothing", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "silent")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		ended(t, rt, true, session.TurnCompleted, "")
	})
	// The service waits for the turn it was told is coming. When none comes, the turn is opened
	// and closed here so that it does not wait for ever.
	t.Run("and Grok refuses the message", func(t *testing.T) {
		rt, _ := held(t, "hold-race-refused")
		send(t, rt, "more")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		e := ended(t, rt, true, session.TurnFailed, "")
		if e.Failure == nil || !strings.Contains(e.Failure.Message, "Grok did not take the message") || !strings.Contains(e.Failure.Message, "The session is closing.") {
			t.Fatalf("turn: %+v %+v", e, e.Failure)
		}
	})
	t.Run("and Grok starts nothing for it", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "unseen")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		ended(t, rt, true, session.TurnCompleted, "")
	})
	// A turn for a background task starts as the message arrives. Grok names it as running the
	// way it names a message's, and reads the message in it: that turn is the message's.
	t.Run("and a background task's turn takes it", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "woken")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		ended(t, rt, true, session.TurnCompleted, "the wake turn's text")
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
}

// A turn Grok started by itself has no prompt whose answer ends it: turn_completed does, and
// so do the person and the end of the process.
func TestATurnOfGroksOwn(t *testing.T) {
	// own starts one that goes on until it is stopped.
	own := func(t *testing.T, how string) session.Runtime {
		rt, _ := held(t, "hold-race")
		send(t, rt, how)
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnStarted {
			t.Fatalf("Grok's turn did not start: %+v", e)
		}
		return rt
	}
	t.Run("steered and stopped", func(t *testing.T) {
		rt := own(t, "linger")
		// A message sent into it is read in it, like any other turn's.
		if err := rt.Steer(session.TurnInput{MessageID: "m2", Text: "more", TurnsEnded: 1}); err != nil {
			t.Fatal(err)
		}
		harnesstest.Until(t, rt, func(e session.AdapterEvent) bool {
			return e.Item != nil && e.Item.Type == "assistant_message" && strings.Contains(string(e.Item.Body), "late: lingersteered: more")
		})
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		if e := end(t, harnesstest.Rest(t, rt, false)); e.Status != session.TurnInterrupted || len(e.Steered) != 0 {
			t.Fatalf("turn: %+v", e)
		}
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	t.Run("the process exits", func(t *testing.T) {
		rt := own(t, "die")
		for {
			e := harnesstest.Next(t, rt)
			if e.Kind == session.EventTurnEnded {
				t.Fatalf("ended as a turn: %+v", e)
			}
			if e.Kind == session.EventExit {
				if e.Status != session.TurnFailed || e.Failure == nil || e.Failure.Class != "transport" {
					t.Fatalf("exit: %+v %+v", e, e.Failure)
				}
				break
			}
		}
		<-rt.Done()
	})
}

// A prompt sent while Grok still has a turn of its own to run waits behind it at Grok's end.
// Here they are one turn, the prompt's: what Grok says for the earlier message, a notice where
// that ends and how, then the prompt's answer. The prompt's answer ends the turn, and what the
// earlier one used is counted with it.
func TestPromptSentBeforeATurnOfGroksOwn(t *testing.T) {
	for _, tc := range []struct {
		name, steer string
		notice      string
		usage       session.Usage
	}{
		{"which finishes", "wait", `{"level":"info","text":"Grok answered a message sent earlier first. This turn's message is next."}`, used},
		{"which fails", "wait-fail", `{"level":"warning","text":"Grok's answer to a message sent earlier failed: The model stopped answering."}`,
			session.Usage{Input: 2 * used.Input, Output: 2 * used.Output, CacheRead: 2 * used.CacheRead, CacheWrite: 2 * used.CacheWrite, Reasoning: 2 * used.Reasoning}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _ := held(t, "hold-late")
			send(t, rt, tc.steer)
			ended(t, rt, false, session.TurnCompleted, "too late for it", "m1")
			events := harnesstest.Turn(t, rt, "report")
			var texts []string
			for _, e := range events {
				if e.Item != nil && e.Item.Status == session.ItemCompleted && (e.Item.Type == "assistant_message" || e.Item.Type == "notice") {
					texts = append(texts, e.Item.Type+" "+string(e.Item.Body))
				}
			}
			if len(texts) != 3 || !strings.Contains(texts[0], "late: "+tc.steer) || texts[1] != "notice "+tc.notice || !strings.Contains(texts[2], "mode=default") {
				t.Fatalf("shown: %q", texts)
			}
			if e := end(t, events); e.Status != session.TurnCompleted || e.Failure != nil || e.Usage == nil || *e.Usage != tc.usage || len(e.Steered) != 0 {
				t.Fatalf("turn: %+v %+v", e, e.Usage)
			}
			// Nothing of the earlier turn is left to end the next one.
			if got := report(t, rt); !strings.Contains(got, "mode=default") {
				t.Fatalf("the session did not go on: %s", got)
			}
		})
	}
}

// Grok's own word on what it did with a message outweighs the order its messages arrive in,
// and an answer that never comes.
func TestSteerOrderings(t *testing.T) {
	// The turn is over at Grok's end and the message's own has begun before the prompt's answer
	// arrives: one turn, held open until both are done, with the usage of both.
	t.Run("its turn begins before the prompt is answered", func(t *testing.T) {
		rt, _ := held(t, "hold-early")
		send(t, rt, "more")
		e := ended(t, rt, false, session.TurnCompleted, "late: more, and on")
		if e.Usage == nil || e.Usage.Output != 2*used.Output {
			t.Fatalf("usage: %+v", e.Usage)
		}
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("a second turn was made of it: %s", got)
		}
	})
	// The interject is never answered, but Grok queued the message: no failed turn is made up
	// beside the one Grok runs.
	t.Run("queued and the interject never answered", func(t *testing.T) {
		interjectWait = 300 * time.Millisecond
		defer func() { interjectWait = 15 * time.Second }()
		rt, _ := held(t, "hold-late")
		send(t, rt, "wait-mute")
		ended(t, rt, false, session.TurnCompleted, "too late for it", "m1")
		if got := harnesstest.Said(harnesstest.Turn(t, rt, "report")); !strings.HasPrefix(got, "late: wait-mute") || !strings.Contains(got, "mode=default") {
			t.Fatalf("said: %q", got)
		}
	})
	// Promised, then taken out of Grok's queue without being run, with no turn open to notice.
	t.Run("its queue entry goes without running", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		send(t, rt, "vanish")
		ended(t, rt, false, session.TurnCompleted, "too late for it", "m1")
		if e := ended(t, rt, true, session.TurnFailed, ""); e.Failure == nil || !strings.Contains(e.Failure.Message, "dropped the message") {
			t.Fatalf("turn: %+v %+v", e, e.Failure)
		}
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	// Its turn begins with a question, before any update: Grok saying it runs is what opens it.
	t.Run("its turn begins by asking", func(t *testing.T) {
		rt, w := held(t, "hold-race")
		send(t, rt, "ask-first")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnStarted {
			t.Fatalf("Grok's turn did not start: %+v", e)
		}
		r := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventRequestOpened }).Request
		if err := rt.Answer(r.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"Red"}}}); err != nil {
			t.Fatal(err)
		}
		ended(t, rt, false, session.TurnCompleted, `answered: {"answers": {"Which colour?": "Red"}, "outcome": "accepted"}`)
		if got := w.answer(t, "5"); !strings.Contains(got, `"accepted"`) {
			t.Fatalf("answer: %s", got)
		}
	})
	t.Run("its turn is said to end twice", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		send(t, rt, "twice")
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		if e := ended(t, rt, true, session.TurnCompleted, "late: twice"); e.Usage != nil {
			t.Fatalf("usage counted from the repeat: %+v", e.Usage)
		}
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("a second turn was made of it: %s", got)
		}
	})
	// The process goes as the message does: the exit is the last thing said.
	t.Run("the process exits with the interject unanswered", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		_ = rt.Steer(session.TurnInput{MessageID: "m1", Text: "die-now"})
		ended(t, rt, false, session.TurnCompleted, "", "m1")
		if e := harnesstest.Next(t, rt); e.Kind != session.EventExit {
			t.Fatalf("after the exit: %+v", e)
		}
		if e, ok := <-rt.Events(); ok {
			t.Fatalf("said after the exit: %+v", e)
		}
	})
}
