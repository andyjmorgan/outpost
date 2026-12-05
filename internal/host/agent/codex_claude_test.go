//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func lines(t *testing.T, st hubtest.State) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(st.Data)), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not a JSON line: %q", l)
		}
		out = append(out, m)
	}
	return out
}

func TestCodexAttachShared(t *testing.T) {
	r := start(t)
	var res wire.CodexAttachResult
	must(t, r.host.Call(r.ctx, wire.MethodCodexAttach, wire.CodexAttachParams{Daemon: wire.Ptr("shared"), ID: wire.Ptr("a1")}, &res))
	if res.Version != "0.99.1" || res.Daemon != "shared" || res.Channel%2 != 1 {
		t.Fatalf("attach: %+v", res)
	}
	var steps []string
	for _, want := range []string{"probe", "version", "boot", "ready"} {
		note, err := r.host.Notification(r.ctx, wire.MethodCodexStep)
		must(t, err)
		var p wire.CodexStepParams
		must(t, json.Unmarshal(note.Params, &p))
		if p.Step != want || wire.Val(p.ID, "") != "a1" {
			t.Fatalf("step %q (id %v), want %q", p.Step, p.ID, want)
		}
		steps = append(steps, p.Step)
	}
	// The daemon is started in the background (nohup … &): wait for its mark.
	logData := waitFakeLog(r, func(log string) bool { return strings.Contains(log, "boot") })
	if !strings.Contains(string(logData), "boot") || !strings.Contains(string(logData), "pkill -9") {
		t.Fatalf("boot payload did not run as Desktop's: %q", logData)
	}

	ch := r.host.Chan(res.Channel)
	// Two messages in one chunk, a third split across chunks.
	must(t, ch.Send(r.ctx, []byte(`{"id":1,"method":"initialize"}`+"\n"+`{"id":2,"method":"thread/list"}`+"\n"+`{"id":3,`)))
	must(t, ch.Send(r.ctx, []byte(`"method":"x"}`+"\n")))
	st, err := ch.Wait(r.ctx, func(st hubtest.State) bool { return strings.Count(string(st.Data), "\n") >= 3 || st.Err != "" })
	must(t, err)
	msgs := lines(t, st)
	if len(msgs) != 3 || msgs[0]["id"] != float64(1) || msgs[2]["id"] != float64(3) {
		t.Fatalf("echoes: %v", msgs)
	}
	// The proxy pinged on connect; the agent answers with a pong. The pong goes out from the
	// reading side while the client's messages go in from the other, so it need not beat them.
	if logData = waitFakeLog(r, func(log string) bool { return strings.Contains(log, "pong") }); strings.Count(string(logData), "pong") != 1 {
		t.Fatalf("pongs seen by the proxy: %q", logData)
	}
	// A fragmented message arrives whole, as one line.
	must(t, ch.Send(r.ctx, []byte(`{"id":4,"method":"big"}`+"\n")))
	st, err = ch.Wait(r.ctx, func(st hubtest.State) bool { return strings.Count(string(st.Data), "\n") >= 4 || st.Err != "" })
	must(t, err)
	if big := lines(t, st)[3]; len(big["result"].(map[string]any)["big"].(string)) != 200000 {
		t.Fatal("fragmented message not reassembled")
	}
	// The exec dying fails the channel; no reconnect inside the agent.
	must(t, ch.Send(r.ctx, []byte(`{"id":5,"method":"crash"}`+"\n")))
	st, err = ch.Wait(r.ctx, func(st hubtest.State) bool { return st.Err != "" })
	must(t, err)
	if !strings.Contains(st.Err, "fake proxy crashed") {
		t.Fatalf("stream.error: %q", st.Err)
	}

	// Attach again and detach: the proxy gets a close frame.
	must(t, r.host.Call(r.ctx, wire.MethodCodexAttach, wire.CodexAttachParams{}, &res))
	var ok wire.OkResult
	must(t, r.host.Call(r.ctx, wire.MethodCodexDetach, wire.CodexDetachParams{Channel: res.Channel}, &ok))
	// The second attach ran the boot payload again, which detached a second daemon that writes
	// its mark under the temp home: wait for that too, or it can land while t.TempDir is being
	// removed.
	logData = waitFakeLog(r, func(log string) bool {
		return strings.Contains(log, "closed") && strings.Count(log, "boot") >= 2
	})
	if !strings.Contains(string(logData), "closed") || strings.Count(string(logData), "boot") != 2 || strings.Contains(string(logData), "unmasked") {
		t.Fatalf("detach: %q", logData)
	}
	var we *wire.Error
	if err := r.host.Call(r.ctx, wire.MethodCodexDetach, wire.CodexDetachParams{Channel: res.Channel}, nil); !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("detach twice: %v", err)
	}
}

// waitFakeLog polls the fake codex's log until done accepts it or 5s pass, and returns it.
func waitFakeLog(r *rig, done func(log string) bool) []byte {
	var data []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if data, _ = os.ReadFile(filepath.Join(r.home, ".codex", "fake-codex.log")); done(string(data)) {
			break
		}
	}
	return data
}

func TestCodexAttachProcess(t *testing.T) {
	r := start(t)
	var res wire.CodexAttachResult
	must(t, r.host.Call(r.ctx, wire.MethodCodexAttach, wire.CodexAttachParams{Daemon: wire.Ptr("process")}, &res))
	ch := r.host.Chan(res.Channel)
	must(t, ch.Send(r.ctx, []byte(`{"id":1,"method":"initialize"}`+"\n")))
	st, err := ch.WaitFor(r.ctx, "\n")
	must(t, err)
	if m := lines(t, st); len(m) != 1 || m[0]["echo"].(map[string]any)["method"] != "initialize" {
		t.Fatalf("stdio echo: %q", st.Data)
	}
	// The plane's eof ends the private app-server.
	must(t, ch.EOF())
	_, err = ch.ReadAll(r.ctx)
	must(t, err)
	var we *wire.Error
	err = r.host.Call(r.ctx, wire.MethodCodexAttach, wire.CodexAttachParams{Daemon: wire.Ptr("nope")}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeBadParams {
		t.Fatalf("bad daemon: %v", err)
	}
}

func TestClaudeSpawnRegistry(t *testing.T) {
	r := start(t)
	work := filepath.Join(r.home, "work")
	must(t, os.Mkdir(work, 0o755))
	var res wire.ClaudeSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{
		Cwd: "work", Model: wire.Ptr("claude-haiku-5-5"), PermissionMode: wire.Ptr("default"), Name: wire.Ptr("fix the build"),
		Owner:   &wire.ClaudeOwner{ID: wire.Ptr("u1"), Name: wire.Ptr("Ann")},
		Env:     map[string]*string{"EXTRA": wire.Ptr("1"), "ANTHROPIC_AUTH_TOKEN": wire.Ptr("smuggled")},
		Gateway: &wire.ClaudeGateway{BaseURL: "https://gw.example", IdentityHeader: "X-Slipspace-Identity", IdentityValue: "id-123"},
	}, &res))
	if res.SessionID == "" || res.Channels.Stdin == nil || res.Channels.Stdout == nil {
		t.Fatalf("spawn: %+v", res)
	}
	var got wire.ClaudeSessionResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: res.SessionID}, &got))
	if got.Session.Status != "busy" || wire.Val(got.Session.Owner, wire.ClaudeOwner{}).Name == nil || wire.Val(got.Session.Cwd, "") != work {
		t.Fatalf("busy record: %+v", got.Session)
	}
	out := r.host.Chan(*res.Channels.Stdout)
	st, err := out.WaitFor(r.ctx, "\n")
	must(t, err)
	init := lines(t, st)[0]
	argv := strings.Join(toStrings(init["argv"]), " ")
	for _, want := range []string{"-p --input-format stream-json --output-format stream-json --verbose --permission-prompt-tool stdio",
		"--session-id " + res.SessionID, "--model claude-haiku-5-5", "--permission-mode default"} {
		if !strings.Contains(argv, want) {
			t.Fatalf("argv %q lacks %q", argv, want)
		}
	}
	env := init["env"].(map[string]any)
	if env["ANTHROPIC_BASE_URL"] != "https://gw.example" || env["ANTHROPIC_CUSTOM_HEADERS"] != "X-Slipspace-Identity: id-123" || env["EXTRA"] != "1" {
		t.Fatalf("env: %v", env)
	}
	if secrets := toStrings(init["secrets"]); len(secrets) != 0 {
		t.Fatalf("keys reached the CLI: %v", secrets)
	}
	if init["cwd"] != work {
		t.Fatalf("cwd: %v", init["cwd"])
	}
	// A second spawn of a running session is refused.
	var we *wire.Error
	err = r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work", SessionID: &res.SessionID, Resume: wire.Ptr(true)}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("double spawn: %v", err)
	}
	in := r.host.Chan(*res.Channels.Stdin)
	must(t, in.Send(r.ctx, []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n")))
	must(t, in.EOF())
	data, err := out.ReadAll(r.ctx)
	must(t, err)
	if !strings.Contains(string(data), `"type": "result"`) && !strings.Contains(string(data), `"type":"result"`) {
		t.Fatalf("stream: %q", data)
	}
	_, err = r.host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got = wire.ClaudeSessionResult{}
		must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: res.SessionID}, &got))
		if got.Session.Status == "idle" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got.Session.Status != "idle" || got.Session.LastOffset != int64(len(data)) || got.Session.PID != nil {
		t.Fatalf("after exit: %+v (stdout %d bytes)", got.Session, len(data))
	}

	// Resume, update, list; the file is 0600 and survives a restart of the registry.
	if res.DangerouslySkipPermissions {
		t.Fatal("default mode spawned with --dangerously-skip-permissions")
	}
	// The fake CLI writes no transcript; a real one does on its first turn.
	writeLines(t, filepath.Join(r.home, ".claude", "projects", "-work", got.Session.SessionID+".jsonl"),
		`{"type":"user","cwd":"`+work+`","message":{"role":"user","content":"hi"}}`)
	res = wire.ClaudeSpawnResult{}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work", SessionID: &got.Session.SessionID, Resume: wire.Ptr(true),
		PermissionMode: wire.Ptr("bypassPermissions"), IncludePartialMessages: wire.Ptr(true)}, &res))
	st, err = r.host.Chan(*res.Channels.Stdout).WaitFor(r.ctx, "\n")
	must(t, err)
	if argv := strings.Join(toStrings(lines(t, st)[0]["argv"]), " "); !strings.Contains(argv, "--resume "+res.SessionID) ||
		!strings.Contains(argv, "--permission-mode bypassPermissions") || !strings.Contains(argv, "--dangerously-skip-permissions") ||
		!strings.Contains(argv, "--include-partial-messages") {
		t.Fatalf("resume argv: %q", argv)
	}
	if !res.DangerouslySkipPermissions {
		t.Fatal("bypassPermissions did not report the skip flag")
	}
	got = wire.ClaudeSessionResult{}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: res.SessionID}, &got))
	if !wire.Val(got.Session.DangerouslySkipPermissions, false) {
		t.Fatalf("registry view lacks the skip flag: %+v", got.Session)
	}
	must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: res.ProcessID}, nil))
	_, err = r.host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got = wire.ClaudeSessionResult{}
		must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: res.SessionID}, &got))
		if got.Session.Status == "idle" {
			break
		}
	}
	var upd wire.ClaudeSessionResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsUpdate, map[string]any{"sessionId": res.SessionID, "name": nil, "model": "opus", "lastOffset": 7}, &upd))
	// A cleared name falls back to the transcript's own (here its first prompt).
	if wire.Val(upd.Session.Model, "") != "opus" || wire.Val(upd.Session.Name, "") != "hi" || upd.Session.LastOffset != 7 {
		t.Fatalf("update: %+v", upd.Session)
	}
	var list wire.ClaudeSessionsResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsList, nil, &list))
	if len(list.Sessions) != 1 || list.Sessions[0].LastOffset != 7 {
		t.Fatalf("list: %+v", list)
	}
	stInfo, err := os.Stat(filepath.Join(r.home, ".config", "outpost-host", "claude", "sessions.json"))
	must(t, err)
	if stInfo.Mode().Perm() != 0o600 {
		t.Fatalf("sessions.json mode %v", stInfo.Mode())
	}
	err = r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: "unknown-1"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("get unknown: %v", err)
	}
}

func toStrings(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, x := range list {
			s, _ := x.(string)
			out = append(out, s)
		}
	}
	return out
}

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
}

func TestClaudeHostListImportHistory(t *testing.T) {
	r := start(t)
	projects := filepath.Join(r.home, ".claude", "projects", "-home-u-app")
	long := strings.Repeat("y", 5000)
	writeLines(t, filepath.Join(projects, "idle-1.jsonl"),
		`{"type":"summary","summary":"Fix the build"}`,
		`not json at all`,
		`{"type":"user","cwd":"/home/u/app","version":"2.1.300","gitBranch":"main","timestamp":"2026-11-12T10:00:00Z","uuid":"u1","message":{"role":"user","content":"make it compile"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"meta"}}`,
		`{"type":"user","message":{"role":"user","content":"<command-name>/clear</command-name>"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"hmm","signature":"sig"},{"type":"text","text":"`+long+`"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make"}},{"type":"image","source":{}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok"},{"type":"image"}]}]}}`,
		`{"type":"user","isSidechain":true,"message":{"role":"user","content":"sub-agent"}}`,
	)
	writeLines(t, filepath.Join(projects, "busy-1.jsonl"), `{"type":"user","cwd":"/home/u/app","message":{"role":"user","content":"running"}}`)
	// busy-1 is open in a terminal: this test process's pid is alive.
	writeLines(t, filepath.Join(r.home, ".claude", "sessions", "1.json"), `{"sessionId":"busy-1","pid":`+itoa(os.Getpid())+`,"cwd":"/home/u/app"}`)
	writeLines(t, filepath.Join(r.home, ".claude", "sessions", "2.json"), `{"sessionId":"gone-1","pid":999999999}`)

	var hl wire.ClaudeHostListResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHostList, wire.ClaudeHostListParams{}, &hl))
	byID := map[string]wire.ClaudeHostSession{}
	for _, s := range hl.Sessions {
		byID[s.SessionID] = s
	}
	idle, busy := byID["idle-1"], byID["busy-1"]
	if _, stale := byID["gone-1"]; stale || len(hl.Sessions) != 2 {
		t.Fatalf("hostList: %+v", hl.Sessions)
	}
	if !idle.Importable || idle.Live || idle.Status != "notLoaded" || wire.Val(idle.Cwd, "") != "/home/u/app" ||
		wire.Val(idle.Version, "") != "2.1.300" || wire.Val(idle.Preview, "") != "make it compile" || wire.Val(idle.Summary, "") != "Fix the build" {
		t.Fatalf("idle: %+v", idle)
	}
	if busy.Importable || !busy.Live || busy.Status != "busy" || wire.Val(busy.PID, 0) != int64(os.Getpid()) {
		t.Fatalf("busy: %+v", busy)
	}

	var we *wire.Error
	err := r.host.Call(r.ctx, wire.MethodClaudeSessionsImport, wire.ClaudeImportParams{SessionID: "busy-1"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict || !strings.Contains(we.Message, "busy in a terminal") {
		t.Fatalf("import busy: %v", err)
	}
	var imp wire.ClaudeSessionResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsImport, wire.ClaudeImportParams{SessionID: "idle-1", Owner: &wire.ClaudeOwner{ID: wire.Ptr("u2")}}, &imp))
	if imp.Session.Status != "notLoaded" || wire.Val(imp.Session.Name, "") != "Fix the build" || !wire.Val(imp.Session.Imported, false) {
		t.Fatalf("import: %+v", imp.Session)
	}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHostList, wire.ClaudeHostListParams{}, &hl))
	for _, s := range hl.Sessions {
		if s.SessionID == "idle-1" && (!s.Ours || s.Importable) {
			t.Fatalf("after import: %+v", s)
		}
	}

	var h wire.ClaudeHistoryResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "idle-1"}, &h))
	if len(h.Messages) != 3 || h.Truncated {
		t.Fatalf("history: %d messages, truncated %v: %+v", len(h.Messages), h.Truncated, h.Messages)
	}
	if h.Messages[0].Content != "make it compile" || wire.Val(h.Messages[0].At, "") == "" || h.Messages[0].UUID != "u1" {
		t.Fatalf("first: %+v", h.Messages[0])
	}
	// Every message has its position in the whole history and a uuid: the line's own, or a stand-in.
	for i, m := range h.Messages {
		if m.Position != int64(i) || m.UUID == "" {
			t.Fatalf("message %d: position %d, uuid %q", i, m.Position, m.UUID)
		}
	}
	standIn := h.Messages[2].UUID
	blocks, _ := json.Marshal(h.Messages[1].Content)
	if wire.Val(h.Messages[1].Model, "") != "claude-opus-5-5" || strings.Contains(string(blocks), "signature") ||
		strings.Contains(string(blocks), "image") || !strings.Contains(string(blocks), "[truncated]") || strings.Contains(string(blocks), strings.Repeat("y", 4001)) {
		t.Fatalf("assistant blocks: %s", blocks)
	}
	result, _ := json.Marshal(h.Messages[2].Content)
	if !strings.Contains(string(result), `"tool_use_id":"t1"`) || strings.Contains(string(result), "image") {
		t.Fatalf("tool result: %s", result)
	}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "idle-1", Limit: wire.Ptr[int64](1)}, &h))
	if len(h.Messages) != 1 || !h.Truncated || h.Messages[0].Position != 2 || h.Messages[0].UUID != standIn {
		t.Fatalf("limited history: %+v", h)
	}
	// before pages back from a message, by its uuid; an empty one is no cursor.
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "idle-1", Limit: wire.Ptr[int64](1), Before: wire.Ptr(standIn)}, &h))
	if len(h.Messages) != 1 || !h.Truncated || h.Messages[0].Position != 1 {
		t.Fatalf("history before the last message: %+v", h)
	}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "idle-1", Before: wire.Ptr(h.Messages[0].UUID)}, &h))
	if len(h.Messages) != 1 || h.Truncated || h.Messages[0].UUID != "u1" || h.Messages[0].Position != 0 {
		t.Fatalf("history before the second message: %+v", h)
	}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "idle-1", Before: wire.Ptr("")}, &h))
	if len(h.Messages) != 3 || h.Truncated {
		t.Fatalf("history with an empty before: %+v", h)
	}
	for _, session := range []string{"idle-1", "never-ran"} {
		err = r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: session, Before: wire.Ptr("no-such-uuid")}, &h)
		if !errors.As(err, &we) || we.Code != wire.CodeNotFound || !strings.Contains(we.Message, "no-such-uuid") || !strings.Contains(we.Message, session) {
			t.Fatalf("history before an unknown message in %s: %v", session, err)
		}
	}

	// Sub-agents: their own transcripts under <session>/subagents, placed by time under the Agent
	// call their meta names; one without a toolUseId is left out.
	writeLines(t, filepath.Join(projects, "sub-1.jsonl"),
		`{"type":"user","timestamp":"2026-11-12T10:00:00Z","uuid":"m1","message":{"role":"user","content":"look around"}}`,
		`{"type":"assistant","timestamp":"2026-11-12T10:00:01Z","uuid":"m2","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_agent","name":"Agent","input":{"subagent_type":"Explore"}}]}}`,
		`{"type":"user","timestamp":"2026-11-12T10:00:09Z","uuid":"m3","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent","content":"mapped"}]}}`,
		`{"type":"assistant","timestamp":"2026-11-12T10:00:10Z","uuid":"m4","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]}}`,
	)
	subagents := filepath.Join(projects, "sub-1", "subagents")
	writeLines(t, filepath.Join(subagents, "agent-a1.jsonl"),
		`{"type":"user","isSidechain":true,"agentId":"a1","timestamp":"2026-11-12T10:00:02Z","uuid":"s1","message":{"role":"user","content":"map it"}}`,
		`{"type":"attachment","isSidechain":true,"agentId":"a1","timestamp":"2026-11-12T10:00:02Z"}`,
		`{"type":"assistant","isSidechain":true,"agentId":"a1","timestamp":"2026-11-12T10:00:03Z","uuid":"s2","message":{"role":"assistant","content":[{"type":"text","text":"Reading."}]}}`,
	)
	writeLines(t, filepath.Join(subagents, "agent-a1.meta.json"), `{"agentType":"Explore","toolUseId":"toolu_agent"}`)
	writeLines(t, filepath.Join(subagents, "agent-a2.jsonl"),
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-11-12T10:00:04Z","uuid":"orphan","message":{"role":"assistant","content":[{"type":"text","text":"lost"}]}}`)
	writeLines(t, filepath.Join(subagents, "agent-a2.meta.json"), `{"agentType":"Explore"}`)
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "sub-1"}, &h))
	var order []string
	for _, m := range h.Messages {
		order = append(order, m.UUID+"@"+wire.Val(m.ParentToolUseID, ""))
		if m.Position != int64(len(order)-1) {
			t.Fatalf("sub-agent history: %s has position %d", m.UUID, m.Position)
		}
	}
	if got := strings.Join(order, " "); got != "m1@ m2@ s1@toolu_agent s2@toolu_agent m3@ m4@" || h.Truncated {
		t.Fatalf("sub-agent history: %s (truncated %v)", got, h.Truncated)
	}
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "sub-1", Limit: wire.Ptr[int64](2)}, &h))
	if len(h.Messages) != 2 || !h.Truncated || h.Messages[1].UUID != "m4" || h.Messages[1].Position != 5 {
		t.Fatalf("limited sub-agent history: %+v", h)
	}
	// Paging back through the session's and its sub-agent's messages: no gap, no repeat.
	order = nil
	for before := "m3"; ; before = h.Messages[0].UUID {
		must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "sub-1", Limit: wire.Ptr[int64](2), Before: wire.Ptr(before)}, &h))
		for i := len(h.Messages) - 1; i >= 0; i-- {
			order = append(order, h.Messages[i].UUID+"#"+itoa(int(h.Messages[i].Position)))
		}
		if !h.Truncated {
			break
		}
	}
	if got := strings.Join(order, " "); got != "s2#3 s1#2 m2#1 m1#0" {
		t.Fatalf("paged sub-agent history: %s", got)
	}

	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: "never-ran"}, &h))
	if len(h.Messages) != 0 || h.Truncated {
		t.Fatalf("no transcript: %+v", h)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
