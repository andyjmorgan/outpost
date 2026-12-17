//go:build unix

package opencode

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestCommandRecording(t *testing.T) {
	unknown := make(chan string, 8)
	a := &Adapter{
		Env: harnesstest.Env(t, "testdata/fakecli", "FAKE_OPENCODE_UNKNOWN=1"),
		OnUnknown: func(where string, raw json.RawMessage) {
			unknown <- where
		},
	}
	s := session.Session{Mode: session.ModeAsk, Cwd: t.TempDir()}
	rt := harnesstest.Open(t, a, s)
	s.NativeID = harnesstest.Next(t, rt).NativeSessionID
	if s.NativeID == nil {
		t.Fatal("missing native session ID")
	}
	for _, interrupt := range []bool{false, true} {
		if err := rt.StartTurn(session.TurnInput{Text: "Run pwd"}); err != nil {
			t.Fatal(err)
		}
		req := harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
		select {
		case where := <-unknown:
			if where != "opencode update future_update" {
				t.Fatalf("unexpected report: %s", where)
			}
		default:
			t.Fatal("missing report for unknown OpenCode update")
		}
		if req.Kind != "command" || req.Title != "pwd" {
			t.Fatalf("permission: %+v", req)
		}
		if interrupt {
			if err := rt.Interrupt(); err != nil {
				t.Fatal(err)
			}
		} else if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err != nil {
			t.Fatal(err)
		}
		events := harnesstest.Rest(t, rt, false)
		end := events[len(events)-1]
		if interrupt {
			if end.Status != session.TurnInterrupted {
				t.Fatalf("interrupted turn: %+v", end)
			}
			continue
		}
		if harnesstest.Said(events) != "done" || end.Usage == nil || end.Usage.Input != 82 {
			t.Fatalf("turn: %+v", end)
		}
		var command bool
		for _, e := range events {
			if e.Item == nil || e.Item.Type != "command" || e.Item.Status != session.ItemCompleted {
				continue
			}
			var body struct {
				Command, Output string
				ExitCode        *int
			}
			_ = json.Unmarshal(e.Item.Body, &body)
			command = body.Command == "pwd" && body.Output != "" && body.ExitCode != nil && *body.ExitCode == 0
		}
		if !command {
			t.Fatal("missing completed shell command with output and exit code")
		}
	}
	resumed := harnesstest.Open(t, a, s)
	if id := harnesstest.Next(t, resumed).NativeSessionID; id == nil || *id != *s.NativeID {
		t.Fatal("resume changed identity")
	}
	s.ForkedFrom = &session.ForkedFrom{NativeID: *s.NativeID}
	s.NativeID = nil
	fork := harnesstest.Open(t, a, s)
	if id := harnesstest.Next(t, fork).NativeSessionID; id == nil || *id == s.ForkedFrom.NativeID {
		t.Fatal("fork reused source")
	}
}
func TestOpenCodePermissions(t *testing.T) {
	for _, c := range []struct {
		mode                  string
		plan                  bool
		fallback, edit, fetch string
	}{
		{"ask", false, "ask", "", ""}, {"accept-edits", false, "ask", "allow", ""}, {"auto", false, "ask", "allow", "allow"}, {"full-access", false, "allow", "", ""}, {"full-access", true, "deny", "", ""},
	} {
		r, err := permissions(c.mode, c.plan)
		if err != nil || r["*"] != c.fallback || r["edit"] != c.edit || r["webfetch"] != c.fetch {
			t.Errorf("%+v: %v %v", c, r, err)
		}
	}
	if _, err := permissions("unknown", false); err == nil {
		t.Fatal("accepted unknown mode")
	}
}

func TestModelRecording(t *testing.T) {
	data, err := os.ReadFile("testdata/models-1.19.6.txt")
	if err != nil {
		t.Fatal(err)
	}
	list, err := models(data)
	if err != nil || len(list) != 2 || list[0].ID != "opencode/big-pickle" || !slices.Equal(list[1].Efforts, []string{"high", "low", "max"}) {
		t.Fatalf("catalog: %v %v", list, err)
	}
	if _, err := models([]byte("provider/missing\n{}\n")); err == nil {
		t.Fatal("accepted malformed catalog")
	}
}

func TestModelIDs(t *testing.T) {
	list, err := modelIDs([]byte("opencode/big-pickle\nopenrouter/anthropic/claude-x\n\n"))
	if err != nil || len(list) != 2 || list[0].ID != "opencode/big-pickle" || list[1].Label != "openrouter/anthropic/claude-x" {
		t.Fatalf("catalog: %v %v", list, err)
	}
	for _, bad := range []string{"", "no-provider\n", "a/b {\n"} {
		if _, err := modelIDs([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSupportsACP(t *testing.T) {
	for v, want := range map[string]bool{"1.19.6": true, "1.20.0": true, "2.5.1": true, "1.19.5": false, "0.9.0": false, "": false} {
		if SupportsACP(v) != want {
			t.Errorf("SupportsACP(%q) = %v", v, !want)
		}
	}
}
