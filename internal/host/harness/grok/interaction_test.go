//go:build unix

package grok

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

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
	return until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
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
			if tc.word == "question" {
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
			if e := end(t, rest(t, rt, false)); e.Status != session.TurnCompleted {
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
		again := until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		if again.Key == req.Key || !strings.Contains(plan(again), "`times(a, b)`") {
			t.Fatalf("second plan: %+v %s", again, again.Detail)
		}
		if err := rt.Answer(again.Key, session.Answer{Decision: "decline"}); err != nil {
			t.Fatal(err)
		}
		third := until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		if err := rt.Answer(third.Key, session.Answer{Decision: "accept", Feedback: "not passed on"}); err != nil {
			t.Fatal(err)
		}
		events := rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != "plan approved" {
			t.Fatalf("turn: %+v %q", e, saidIn(events))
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
	t.Run("abandon", func(t *testing.T) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeAsk, Plan: true})
		req := asked(t, rt, "plan-exit")
		if err := rt.Answer(req.Key, session.Answer{Decision: "cancel"}); err != nil {
			t.Fatal(err)
		}
		events := rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != "plan abandoned" || w.answer(t, "5") != `{"outcome":"abandoned"}` {
			t.Fatalf("turn: %+v %q, told %s", e, saidIn(events), w.answer(t, "5"))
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
		if e := end(t, rest(t, rt, false)); e.Status != session.TurnCompleted {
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
			if e := end(t, rest(t, rt, false)); e.Status != session.TurnCompleted || w.answer(t, "5") != tc.want {
				t.Fatalf("turn: %+v, Grok was told %s", e, w.answer(t, "5"))
			}
		})
	}
	// A link to open is not shown yet: cancelled at once, and the person is told.
	t.Run("link", func(t *testing.T) {
		rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
		events := turn(t, rt, "elicit-url")
		order, got := items(events)
		if len(order) != 1 || !strings.HasPrefix(got[order[0]], "notice completed ") || !strings.Contains(got[order[0]], "probe asked to open a link") || !strings.Contains(got[order[0]], `"level":"warning"`) {
			t.Fatalf("items: %v", got)
		}
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != `elicit-url: {"outcome": "cancel"}` {
			t.Fatalf("turn: %+v %q", e, saidIn(events))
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
			events := rest(t, rt, false)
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
		e := next(t, rt)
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

func TestSteer(t *testing.T) {
	// held starts a turn that waits, and returns once it is running.
	held := func(t *testing.T, word string) (session.Runtime, *written) {
		a := fixture(t)
		w := tap(a)
		rt := connect(t, a, session.Session{Mode: session.ModeFullAccess})
		if err := rt.StartTurn(session.TurnInput{Text: word}); err != nil {
			t.Fatal(err)
		}
		until(t, rt, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Type == "command" })
		return rt, w
	}
	// own reads the turn Grok starts by itself for a message it did not take into the turn.
	own := func(t *testing.T, rt session.Runtime) {
		t.Helper()
		events := rest(t, rt, true)
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != "late: more" || len(e.Steered) != 0 {
			t.Fatalf("Grok's own turn: %+v %q", e, saidIn(events))
		}
	}

	t.Run("into the turn", func(t *testing.T) {
		rt, w := held(t, "hold")
		if err := rt.Steer(session.TurnInput{MessageID: "m1", Text: "more"}); err != nil {
			t.Fatal(err)
		}
		events := rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != "steered: more" || len(e.Steered) != 0 {
			t.Fatalf("turn: %+v %q", e, saidIn(events))
		}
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
	// Sent as the turn was stopping, the message is queued by Grok and run as a turn of its
	// own. The turn's end names it, so the service gives it the turn that is coming.
	t.Run("as the turn stops", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		if err := rt.Steer(session.TurnInput{MessageID: "m1", Text: "more"}); err != nil {
			t.Fatal(err)
		}
		events := rest(t, rt, false)
		if e := end(t, events); e.Status != session.TurnCompleted || saidIn(events) != "too late for it" || !slices.Equal(e.Steered, []string{"m1"}) {
			t.Fatalf("turn: %+v %q", e, saidIn(events))
		}
		own(t, rt)
		if got := report(t, rt); !strings.Contains(got, "mode=default") {
			t.Fatalf("the session did not go on: %s", got)
		}
	})
	// Sent as the turn ended at Grok's end, before this side knew: Grok starts a turn for it
	// at once, which is shown as a turn Grok started.
	t.Run("as the turn ends", func(t *testing.T) {
		rt, _ := held(t, "hold-race")
		if err := rt.Steer(session.TurnInput{MessageID: "m1", Text: "more"}); err != nil {
			t.Fatal(err)
		}
		if e := end(t, rest(t, rt, false)); e.Status != session.TurnCompleted || len(e.Steered) != 0 {
			t.Fatalf("turn: %+v", e)
		}
		own(t, rt)
	})
	// Stopped by the person with a message still in Grok's queue: no turn is promised for it.
	t.Run("then stopped", func(t *testing.T) {
		rt, _ := held(t, "hold-late")
		if err := rt.Steer(session.TurnInput{MessageID: "m1", Text: "stay"}); err != nil {
			t.Fatal(err)
		}
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		if e := end(t, rest(t, rt, false)); e.Status != session.TurnInterrupted || len(e.Steered) != 0 {
			t.Fatalf("turn: %+v", e)
		}
	})
}
