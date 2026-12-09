//go:build unix

package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// Both cases run the registered host RPC handlers with an isolated state store. The live one
// spends six short prompts (one starts a sub-agent) of the machine's own Grok subscription, so it
// is asked for by name and still skips where grok is missing or signed out.
func TestGrokSessionAPI(t *testing.T) { checkGrokHost(t, false) }
func TestLiveGrokSessionAPI(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_GROK") != "1" {
		t.Skip("set OUTPOST_LIVE_GROK=1 to use the signed-in Grok CLI")
	}
	if _, err := exec.LookPath("grok"); err != nil {
		t.Skip("grok not installed")
	}
	home, err := os.UserHomeDir()
	must(t, err)
	if _, err := os.Stat(filepath.Join(home, ".grok", "auth.json")); err != nil {
		t.Skip("grok is not signed in")
	}
	checkGrokHost(t, true)
}

func checkGrokHost(t *testing.T, live bool) {
	home := testdir.New(t)
	env := os.Environ()
	if !live {
		dir, err := filepath.Abs("../harness/grok/testdata/fakecli")
		must(t, err)
		env = []string{"HOME=" + home, "PATH=" + dir + ":/usr/bin:/bin"}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	a := agent.New(agent.Options{Home: home, StateDir: testdir.New(t), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	hello := a.Hello().Grok
	wantModes := []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}
	if hello == nil || !slices.Equal(hello.PermissionModes, wantModes) {
		t.Fatalf("inventory: %+v", hello)
	}
	call := func(method string, args any, scopes ...string) (any, error) {
		raw, err := json.Marshal(args)
		must(t, err)
		handler, _, ok := a.Router.Lookup(method)
		if !ok {
			t.Fatalf("missing method %s", method)
		}
		return handler(&rpc.Call{Ctx: ctx, Method: method, Params: raw, Caller: rpc.Caller{Scopes: scopes}})
	}
	p := wire.HarnessParams{Harness: wire.HarnessGrok}
	v, err := call(wire.MethodModelsList, p)
	must(t, err)
	models := v.(wire.ModelsListResult).Models
	if len(models) == 0 {
		t.Fatal("empty model list")
	}
	v, err = call(wire.MethodUsageRead, p)
	must(t, err)
	limits := v.(wire.UsageReadResult).Limits
	if len(limits) == 0 {
		t.Fatal("no usage limit")
	}
	id := "ses_grok_test"
	cmd := func(op string, args map[string]any, scopes ...string) error {
		raw, err := json.Marshal(args)
		must(t, err)
		c := wire.Command{ID: wire.NewUUID(), Args: raw, Op: op}
		if op != "session.start" {
			c.SessionID = &id
		}
		_, err = call(wire.MethodCommand, c, scopes...)
		return err
	}
	// reply waits for the nth turn to complete and returns what the agent said in it.
	reply := func(n int) string {
		for {
			sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
			must(t, err)
			sub.Close()
			if snap.Session.Status == session.StatusFailed {
				t.Fatalf("session failed: %+v", snap.Session.LastError)
			}
			if len(snap.Turns) == n && snap.Turns[n-1].Status == session.TurnCompleted {
				if snap.Session.NativeID == nil {
					t.Fatal("missing Grok session id")
				}
				var said []string
				for _, item := range snap.Items {
					if item.Type == "assistant_message" && item.TurnID == snap.Turns[n-1].ID {
						said = append(said, string(item.Body))
					}
				}
				return strings.Join(said, "\n")
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for turn %d: %v", n, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	args := map[string]any{"harness": "grok", "sessionId": id, "cwd": home, "mode": "yolo"}
	if err := cmd("session.start", args, "terminal", "steer"); err == nil {
		t.Fatal("accepted unknown mode")
	}
	args["mode"] = "full-access"
	if err := cmd("session.start", args); err == nil {
		t.Fatal("accepted unprivileged full-access start")
	}

	// The fake answers "report" with the state the CLI was started and set up in.
	first, second := "report", "report"
	wantFirst, wantSecond := "launch=", "launch=acceptEdits"
	if live {
		wantFirst, wantSecond = "OUTPOST-"+wire.NewUUID()[:8], "OUTPOST-"+wire.NewUUID()[:8]
		first, second = "Reply with exactly "+wantFirst+". Use no tools.", "Reply with exactly "+wantSecond+". Use no tools."
	}
	args["mode"], args["prompt"] = "ask", first
	must(t, cmd("session.start", args, "steer"))
	if got := reply(1); !strings.Contains(got, wantFirst) {
		t.Fatalf("first turn said %q, want %q", got, wantFirst)
	}
	sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
	must(t, err)
	sub.Close()
	native := *snap.Session.NativeID

	// Accept edits is fixed when the CLI starts, so the next turn runs in a new process that
	// resumes the same conversation.
	must(t, cmd("session.configure", map[string]any{"mode": "accept-edits"}, "steer"))
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": second}, "steer"))
	if got := reply(2); !strings.Contains(got, wantSecond) {
		t.Fatalf("second turn said %q, want %q", got, wantSecond)
	}
	sub, snap, _, err = a.Sessions2.Subscribe(ctx, id, 0)
	must(t, err)
	sub.Close()
	if snap.Session.Mode != session.ModeAcceptEdits || *snap.Session.NativeID != native {
		t.Fatalf("after the mode change: mode %s, id %s (was %s)", snap.Session.Mode, *snap.Session.NativeID, native)
	}
	// watch reads the session until done says it has what it was waiting for.
	watch := func(what string, done func(*session.Snapshot) bool) *session.Snapshot {
		for {
			sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
			must(t, err)
			sub.Close()
			if snap.Session.Status == session.StatusFailed {
				t.Fatalf("session failed: %+v", snap.Session.LastError)
			}
			if done(snap) {
				return snap
			}
			select {
			case <-ctx.Done():
				// What the session did get to, for a live run that stalled.
				for _, turn := range snap.Turns {
					t.Logf("turn %d: %s", turn.Ordinal, turn.Status)
				}
				for _, item := range snap.Items {
					t.Logf("%s %s %.200s", item.Type, item.Status, item.Body)
				}
				t.Fatalf("waiting for %s: %v", what, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}

	// A question of Grok's own is put to the person, and their answer is what Grok is given.
	ask := "question"
	if live {
		ask = "Test of your question tool: in ONE call ask me one question, 'Which colour?', single-select with the options Red and Blue. Then reply with exactly the raw answer text you received, verbatim, and nothing else."
	}
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": ask}, "steer"))
	var open *session.Request
	watch("Grok's question", func(snap *session.Snapshot) bool {
		for _, r := range snap.Requests {
			if r.Status == session.RequestPending {
				open = r
			}
		}
		return open != nil
	})
	if open.Kind != "question" || len(open.Questions) != 1 || open.Questions[0].Text != "Which colour?" || len(open.Questions[0].Options) != 2 {
		t.Fatalf("question: %+v", open)
	}
	must(t, cmd("request.answer", map[string]any{"requestId": open.ID, "decision": "accept", "answers": map[string][]string{open.Questions[0].ID: {"Blue"}}}, "steer"))
	// Grok words the answer its own way, and may name the option in lower case.
	if got := reply(3); !strings.Contains(strings.ToLower(got), "blue") {
		t.Fatalf("after the answer Grok said %q", got)
	}

	// A message sent while Grok is working goes into the turn it is working on.
	work, marker := "hold", "OUTPOST-"+wire.NewUUID()[:8]
	if live {
		work = "Write a story of about 150 words about a lighthouse. Use no tools."
	}
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": work}, "steer"))
	watch("the fourth turn to run", func(snap *session.Snapshot) bool {
		return len(snap.Turns) == 4 && snap.Turns[3].Status == session.TurnRunning
	})
	steered := wire.NewUUID()
	must(t, cmd("turn.send", map[string]any{"messageId": steered, "text": "End your reply with the line " + marker + ".", "delivery": "steer"}, "steer"))
	snap = watch("the steered message's answer", func(snap *session.Snapshot) bool {
		last := snap.Turns[len(snap.Turns)-1]
		if last.Status != session.TurnCompleted || snap.Session.ActiveTurnID != nil {
			return false
		}
		for _, item := range snap.Items {
			if item.Type == "assistant_message" && strings.Contains(string(item.Body), marker) {
				return true
			}
		}
		// Grok may still be about to answer it in a turn of its own.
		return false
	})
	where := "the turn it was sent into"
	if len(snap.Turns) != 4 {
		// Sent as the turn was ending, Grok answers it in a turn it starts itself.
		where = "a turn of its own"
		if !live {
			t.Fatalf("the steered message got %d turns", len(snap.Turns))
		}
	}
	if !live {
		// The stand-in can be told to take a message too late for the turn. Grok then answers
		// it in a turn it starts itself, and the message moves to that turn.
		must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": "hold-late"}, "steer"))
		watch("the fifth turn to run", func(snap *session.Snapshot) bool {
			return len(snap.Turns) == 5 && snap.Turns[4].Status == session.TurnRunning
		})
		late := wire.NewUUID()
		must(t, cmd("turn.send", map[string]any{"messageId": late, "text": "more", "delivery": "steer"}, "steer"))
		if got := reply(6); !strings.Contains(got, "late: more") {
			t.Fatalf("Grok's own turn said %q", got)
		}
		snap = watch("the session to settle", func(snap *session.Snapshot) bool { return snap.Session.ActiveTurnID == nil })
		moved := slices.ContainsFunc(snap.Items, func(item *session.Item) bool { return item.ID == late && item.TurnID == snap.Turns[5].ID })
		if !moved || snap.Turns[5].Trigger != "steer" || snap.Turns[4].Status != session.TurnCompleted {
			t.Fatalf("the late message moved %v; turns %+v %+v", moved, snap.Turns[4], snap.Turns[5])
		}
	}

	// A command left in the background is one of the session's tasks until Grok says how it
	// ended, and the turn Grok then starts by itself is shown as a turn of the session.
	must(t, cmd("session.configure", map[string]any{"mode": "full-access"}, "terminal", "steer"))
	background, printed := "bg", "late"
	if live {
		printed = "OUTPOST-" + wire.NewUUID()[:8]
		background = "Start the shell command `sleep 8; echo " + printed + "` in the background (block_until_ms 0). Do not wait for it or check it. End your turn immediately, replying only STARTED. When it later completes, reply only with its output."
	}
	said := func(snap *session.Snapshot, turn *session.Turn, text string) bool {
		return slices.ContainsFunc(snap.Items, func(item *session.Item) bool {
			return item.TurnID == turn.ID && item.Type == "assistant_message" && strings.Contains(string(item.Body), text)
		})
	}
	turns := len(snap.Turns)
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": background}, "steer"))
	listed := false
	snap = watch("the turn Grok starts when the command ends", func(snap *session.Snapshot) bool {
		listed = listed || len(snap.Session.BackgroundTasks) == 1 && snap.Session.BackgroundTasks[0].Kind == "command"
		if snap.Session.ActiveTurnID != nil || len(snap.Session.BackgroundTasks) > 0 || len(snap.Turns) <= turns {
			return false
		}
		return slices.ContainsFunc(snap.Turns[turns:], func(turn *session.Turn) bool {
			return turn.Trigger == "background" && turn.Status == session.TurnCompleted && said(snap, turn, printed)
		})
	})
	// The stand-in's command is over at once, so only a real one is sure to be seen running;
	// the stand-in's is seen running below, where it is left to.
	if recent := snap.Session.RecentTasks; live && !listed || len(recent) != 1 || recent[0].Status != session.TaskCompleted || recent[0].ExitCode == nil || *recent[0].ExitCode != 0 {
		t.Fatalf("the command was listed %v, and ended as %+v", listed, recent)
	}

	// A sub-agent's work is shown under its own item.
	spawn, result := "sub", "3 lines"
	if live {
		result = "OUTPOST-" + wire.NewUUID()[:8]
		spawn = "Spawn ONE subagent in the foreground (run_in_background false) with this prompt: 'Run the shell command `echo " + result + "` and reply with only its output.' Then reply with exactly what it said."
	}
	turns = len(snap.Turns)
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": spawn}, "steer"))
	snap = watch("the sub-agent's turn", func(snap *session.Snapshot) bool {
		return snap.Session.ActiveTurnID == nil && len(snap.Turns) > turns && snap.Turns[turns].Status == session.TurnCompleted
	})
	var card *session.Item
	inside := 0
	for _, item := range snap.Items {
		if item.Type == "subagent" && item.TurnID == snap.Turns[turns].ID {
			card = item
		} else if card != nil && item.ParentItemID != nil && *item.ParentItemID == card.ID {
			inside++
		}
	}
	if card == nil || card.Status != session.ItemCompleted || !strings.Contains(string(card.Body), result) || inside == 0 {
		t.Fatalf("sub-agent: %+v with %d items inside", card, inside)
	}

	if !live {
		// A new permission mode waits while a command runs in the background: starting the
		// process again would end the command without a word. Stopped, the next turn restarts.
		must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": "bg-keep"}, "steer"))
		snap = watch("the command to be left running", func(snap *session.Snapshot) bool {
			return snap.Session.ActiveTurnID == nil && len(snap.Session.BackgroundTasks) == 1
		})
		task := snap.Session.BackgroundTasks[0]
		must(t, cmd("session.configure", map[string]any{"mode": "accept-edits"}, "steer"))
		turns = len(snap.Turns)
		must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": "report"}, "steer"))
		if got := reply(turns + 1); strings.Contains(got, "launch=acceptEdits") {
			t.Fatalf("the process was replaced under a running command: %q", got)
		}
		sub, now, _, err := a.Sessions2.Subscribe(ctx, id, 0)
		must(t, err)
		sub.Close()
		if len(now.Session.BackgroundTasks) != 1 || now.Session.BackgroundTasks[0].ID != task.ID {
			t.Fatalf("the command did not outlive the mode change: %+v", now.Session.BackgroundTasks)
		}
		must(t, cmd("task.stop", map[string]any{"taskId": task.ID}, "steer"))
		for {
			sub, now, _, err := a.Sessions2.Subscribe(ctx, id, 0)
			must(t, err)
			sub.Close()
			if len(now.Session.BackgroundTasks) == 0 && len(now.Session.RecentTasks) > 0 && now.Session.RecentTasks[0].Status == session.TaskStopped {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for the stop: %+v", now.Session.BackgroundTasks)
			case <-time.After(50 * time.Millisecond):
			}
		}
		must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": "report"}, "steer"))
		if got := reply(turns + 2); !strings.Contains(got, "launch=acceptEdits") {
			t.Fatalf("after the stop the turn said %q", got)
		}
	}
	t.Logf("grok %s: %d models, %d limits, a conversation across a restart into accept-edits, a question answered, a message steered into %s, a background command that woke a turn and a sub-agent", hello.Version, len(models), len(limits), where)
}
