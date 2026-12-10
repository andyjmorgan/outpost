package claudecode

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// The transcripts in testdata/recorded come from the real CLI, driven the way the runtime drives
// it. OUTPOST_RECORD=1 records them again (all of them, or OUTPOST_RECORD=name,name), using the
// signed-in CLI on this machine with a throwaway HOME so none of this machine's settings,
// plugins or MCP servers reach the recording. It costs a few cents of model use.
//
//	OUTPOST_RECORD=1 go test ./internal/host/harness/claudecode -run TestRecordTranscripts -timeout 30m
//
// Each line is one of: transcript_start (what was asked), expect_outbound (a line the client
// wrote to the CLI's stdin), emit_inbound (a line the CLI wrote to stdout), runtime_exit.

type scenario struct {
	name        string
	model       string
	mode        string            // --permission-mode
	settings    map[string]any    // --settings
	files       map[string]string // written into the working directory first
	mcp         bool              // attach the echo MCP server below
	signedOut   string            // "bad-key": a key the API rejects; "none": no sign-in at all
	answer      string            // the decision for every permission request
	prompts     []string
	results     []int                           // results to wait for after each prompt
	interruptOn func(frame map[string]any) bool // interrupt the turn when a line matches
}

var scenarios = []scenario{
	{name: "simple", prompts: []string{"Reply with exactly: recorded simple ok"}},
	{name: "multi_turn", prompts: []string{"Reply with exactly: first turn done", "Reply with exactly: second turn done"}},
	{name: "tool_call_read_only", mode: "dontAsk",
		files:   map[string]string{"notes.txt": "alpha\n", "todo.txt": "beta\n"},
		prompts: []string{"Read notes.txt and todo.txt with the Read tool, then reply with exactly: read both"}},
	{name: "tool_call_read_only_on_request", mode: "default", answer: "accept",
		prompts: []string{"Use the Bash tool to run exactly this command: printf 'approved\\n' > approved.txt . Then reply with exactly: wrote it"}},
	{name: "tool_call_denied_write", mode: "default", answer: "decline",
		prompts: []string{"Use the Write tool once to create denied.txt containing: nope. If permission is denied, do not retry or use another tool; reply exactly: write denied"}},
	{name: "claude_permission_denied", mode: "default", settings: map[string]any{"permissions": map[string]any{"deny": []string{"Bash(touch:*)"}}},
		prompts: []string{"Run the shell command: touch blocked.txt . If it is refused, reply 'refused' and stop."}},
	{name: "claude_auto_mode", mode: "auto",
		prompts: []string{"Use the Write tool once to create auto.txt containing exactly: auto mode. Then reply exactly: auto written. Do not use any other tool."}},
	{name: "command_output_streaming",
		prompts: []string{"Run this exact shell command in the foreground and wait for it: `for i in 1 2 3; do printf '\\033[32mline %s\\033[0m\\n' $i; sleep 1; done; printf 'half 50%%\\rall 100%%\\n'`. Then reply exactly: streamed"}},
	// Editing Swift makes the CLI send system/dev_intent once, where its detection is switched on.
	// It was off where this was recorded, so the line after the edit's result was put in by hand,
	// in the shape the flywheel reported (#245). Recorded again without it, a test fails.
	{name: "claude_dev_intent",
		files:   map[string]string{"Greeting.swift": "import SwiftUI\n\nstruct Greeting: View {\n    var body: some View {\n        Text(\"Hello\")\n    }\n}\n"},
		prompts: []string{"Use the Edit tool once to change \"Hello\" to \"Hello, world\" in Greeting.swift, then reply exactly: edited"}},
	{name: "claude_local_bash_task",
		files:   map[string]string{"check.sh": "#!/bin/sh\necho checking\nsleep 1\necho ok\n"},
		prompts: []string{"Run `sh check.sh` with the Bash tool, then reply exactly: check done"}},
	{name: "claude_background_task_wake", results: []int{2, 1},
		prompts: []string{
			"Call the Bash tool with run_in_background true and exactly this command: sleep 6 && echo BACKGROUND_DONE\n" +
				"After the call returns, reply exactly STARTED and stop; do not poll or wait. When its completion is reported later, reply exactly WOKE and stop.",
			"Reply with exactly: AFTER_WAKE"}},
	{name: "claude_background_monitor_wake", results: []int{2},
		prompts: []string{"Call the Monitor tool with description \"Recorded monitor\" and exactly this command: sleep 6 && echo MONITOR_DONE\n" +
			"After the call returns, reply exactly STARTED and stop; do not poll or wait. When its completion is reported later, reply exactly WOKE and stop."}},
	{name: "subagent",
		files:   map[string]string{"a.txt": "first file\n", "b.txt": "second file\n"},
		prompts: []string{"Start two general-purpose subagents with the Agent tool, with run_in_background false, one to read a.txt and one to read b.txt, then reply with what each found."}},
	{name: "claude_nested_subagent_model",
		prompts: []string{"Call the Agent tool once with subagent_type \"general-purpose\", model \"haiku\", and this prompt: " +
			"\"Call the Agent tool once with subagent_type general-purpose and the prompt: Reply with exactly LEAF_OK. Then reply with exactly what that agent said.\" " +
			"When it finishes, reply with exactly what it said."}},
	{name: "web_search", prompts: []string{"Use the WebSearch tool once to search for the Go programming language release notes, then reply exactly: searched"}},
	{name: "claude_mcp_tool_presentation", mcp: true,
		prompts: []string{"Call the echo tool of the recorder MCP server with text \"hello\", then call it again with text \"again\", then reply exactly: echoed twice"}},
	{name: "claude_compact_after_peer_turn", results: []int{1, 1},
		prompts: []string{"Reply with exactly: before compact", "/compact"}},
	{name: "claude_conversation_reset", mode: "default", results: []int{1, 0, 1},
		prompts: []string{"Remember the word LANTERN. Reply with exactly OK.", "/clear", "What word did I ask you to remember? Reply with the word, or NONE if you do not know."}},
	{name: "turn_interrupt", results: []int{0},
		prompts:     []string{"Run the shell command `sleep 30` and only then reply exactly: finished naturally"},
		interruptOn: func(f map[string]any) bool { return f["type"] == "assistant" && hasToolUse(f) }},
	{name: "turn_interrupt_mid_tool", results: []int{0},
		prompts: []string{"Run this exact command: `echo started; sleep 30`. Do not reply until it completes, then reply exactly: finished naturally"},
		interruptOn: func(f map[string]any) bool {
			return f["type"] == "stream_event" && strings.Contains(fmt.Sprint(f["event"]), "message_stop")
		}},
	{name: "claude_result_is_error", signedOut: "bad-key", prompts: []string{"Say hello."}}, // fails sign-in: a 401
	{name: "claude_not_logged_in", signedOut: "none", prompts: []string{"Say hello."}},
	{name: "subagent_background", results: []int{3},
		files: map[string]string{"a.txt": "first file\n", "b.txt": "second file\n"},
		prompts: []string{"Start two general-purpose subagents with the Agent tool, with run_in_background true, one to read a.txt and one to read b.txt. " +
			"Reply exactly STARTED after launching them; when each reports back, reply with what it found."}},
}

func hasToolUse(f map[string]any) bool {
	msg, _ := f["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	for _, b := range blocks {
		if m, _ := b.(map[string]any); m["type"] == "tool_use" {
			return true
		}
	}
	return false
}

// echoMCP is a minimal MCP server over stdio with one tool, for the MCP scenario.
const echoMCP = `import json, sys
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    r = {}
    if m["method"] == "initialize":
        r = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "recorder", "version": "1"}}
    elif m["method"] == "tools/list":
        r = {"tools": [{"name": "echo", "description": "Echo the text back.", "inputSchema": {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]}}]}
    elif m["method"] == "tools/call":
        r = {"content": [{"type": "text", "text": "echo: " + m["params"]["arguments"]["text"]}]}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}) + "\n")
    sys.stdout.flush()
`

func TestRecordTranscripts(t *testing.T) {
	want := os.Getenv("OUTPOST_RECORD")
	if want == "" {
		t.Skip("set OUTPOST_RECORD=1 (or a list of names) to record from the real CLI")
	}
	binary, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	realHome, _ := os.UserHomeDir()
	creds, err := os.ReadFile(filepath.Join(realHome, ".claude", ".credentials.json"))
	if err != nil {
		t.Fatal("the CLI is not signed in on this machine:", err)
	}
	for _, sc := range scenarios {
		if want != "1" && !strings.Contains(","+want+",", ","+sc.name+",") {
			continue
		}
		t.Run(sc.name, func(t *testing.T) { record(t, binary, creds, sc) })
	}
}

func record(t *testing.T, binary string, creds []byte, sc scenario) {
	work := "/tmp/outpost-recording/" + sc.name
	home := "/tmp/outpost-recording/home-" + sc.name
	for _, d := range []string{work, home} {
		_ = os.RemoveAll(d)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer os.RemoveAll(home)
	defer os.RemoveAll(work)
	if sc.signedOut == "" {
		_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
		if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), creds, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Skip the first-run screens a fresh HOME would otherwise show.
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"hasCompletedOnboarding":true}`), 0o600)
	for name, body := range sc.files {
		_ = os.WriteFile(filepath.Join(work, name), []byte(body), 0o644)
	}
	model := cmp.Or(sc.model, "haiku")
	mode := cmp.Or(sc.mode, "bypassPermissions")
	sessionID := newUUID()
	argv := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--replay-user-messages",
		"--permission-prompt-tool", "stdio", "--permission-mode", mode, "--allow-dangerously-skip-permissions",
		"--strict-mcp-config", "--setting-sources", "project", "--session-id", sessionID, "--model", model}
	if sc.settings != nil {
		b, _ := json.Marshal(sc.settings)
		argv = append(argv, "--settings", string(b))
	}
	if sc.mcp {
		script := filepath.Join(home, "echo_mcp.py")
		_ = os.WriteFile(script, []byte(echoMCP), 0o644)
		cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"recorder": map[string]any{"type": "stdio", "command": "python3", "args": []string{script}}}})
		argv = append(argv, "--mcp-config", string(cfg))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, argv...)
	cmd.Dir = work
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=dumb", "LANG=C.UTF-8",
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
	if sc.signedOut == "bad-key" {
		cmd.Env = append(cmd.Env, "ANTHROPIC_API_KEY=sk-ant-api03-outpost-recording-not-a-key")
	}
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	version, _ := exec.Command(binary, "--version").Output()
	var mu sync.Mutex
	var out []map[string]any
	add := func(kind, label string, frame any) {
		mu.Lock()
		out = append(out, map[string]any{"type": kind, "label": label, "frame": frame})
		mu.Unlock()
	}
	write := func(label string, frame map[string]any) {
		b, _ := json.Marshal(frame)
		add("expect_outbound", label, json.RawMessage(b))
		_, _ = stdin.Write(append(b, '\n'))
	}

	write("control_request:initialize", ControlRequest("init-1", map[string]any{"subtype": "initialize", "hooks": nil}))

	results := make(chan struct{}, 16)
	interrupted := make(chan struct{}, 1)
	done := make(chan struct{})
	tr := NewTranslator()
	go func() {
		defer close(done)
		sc2 := bufio.NewScanner(stdout)
		sc2.Buffer(make([]byte, 1<<20), 64<<20)
		asked := false
		for sc2.Scan() {
			line := scrub(append([]byte(nil), sc2.Bytes()...))
			var f map[string]any
			if json.Unmarshal(line, &f) != nil {
				continue
			}
			label, _ := f["type"].(string)
			if s, ok := f["subtype"].(string); ok {
				label += ":" + s
			}
			add("emit_inbound", label, json.RawMessage(line))
			tr.Line(line)
			switch {
			case f["type"] == "result":
				results <- struct{}{}
			case f["type"] == "control_request":
				req, _ := f["request"].(map[string]any)
				if req["subtype"] == "can_use_tool" {
					id, _ := f["request_id"].(string)
					reply, ok := tr.Answer(id, session.Answer{Decision: cmp.Or(sc.answer, "decline")})
					if ok {
						mu.Lock()
						b, _ := json.Marshal(reply)
						mu.Unlock()
						write("control_response:"+fmt.Sprint(req["tool_name"]), mustMap(b))
					}
				}
			}
			if sc.interruptOn != nil && !asked && sc.interruptOn(f) {
				asked = true
				go func() {
					time.Sleep(2 * time.Second)
					tr.Interrupting()
					write("control_request:interrupt", ControlRequest("int-1", map[string]any{"subtype": "interrupt"}))
					interrupted <- struct{}{}
				}()
			}
		}
	}()

	waitResults := func(n int) {
		for i := 0; i < n; i++ {
			select {
			case <-results:
			case <-done:
				return
			case <-time.After(5 * time.Minute):
				t.Fatalf("timed out waiting for result %d", i+1)
			}
		}
	}
	for i, p := range sc.prompts {
		write("user", UserLine(sessionID, newUUID(), p, nil, ""))
		n := 1
		if i < len(sc.results) {
			n = sc.results[i]
		}
		if p == "/clear" {
			time.Sleep(3 * time.Second) // /clear answers with no result line
		}
		waitResults(n)
	}
	if sc.interruptOn != nil {
		select {
		case <-interrupted:
		case <-time.After(3 * time.Minute):
			t.Fatal("the interrupt never fired")
		}
		time.Sleep(5 * time.Second) // let the CLI say what an interrupt looks like
	}
	_ = stdin.Close()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
	err := cmd.Wait()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}

	start := map[string]any{"type": "transcript_start", "provider": "claude", "protocol": "claude-code.stream-json",
		"version": strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(string(version)), "(Claude Code)")), "scenario": sc.name,
		"metadata": map[string]any{"prompts": sc.prompts, "model": model, "permissionMode": mode, "settings": sc.settings,
			"generatedBy": "outpost: go test ./internal/host/harness/claudecode -run TestRecordTranscripts"}}
	f, err := os.Create(filepath.Join("testdata", "recorded", sc.name+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(start)
	for _, l := range out {
		_ = enc.Encode(l)
	}
	_ = enc.Encode(map[string]any{"type": "runtime_exit", "code": code})
}

// scrub takes this machine's account and user out of a line: the CLI's initialize reply names
// the signed-in account, and command output can show the local user and host.
var accountRE = regexp.MustCompile(`"account":\{[^}]*\}`)

func scrub(line []byte) []byte {
	line = accountRE.ReplaceAll(line, []byte(`"account":{"email":"user@example.com","subscriptionType":"Claude Pro","apiProvider":"firstParty"}`))
	if u, err := user.Current(); err == nil && u.Username != "" {
		line = regexp.MustCompile(`\b`+regexp.QuoteMeta(u.Username)+`\b`).ReplaceAll(line, []byte("user"))
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		line = regexp.MustCompile(`\b`+regexp.QuoteMeta(h)+`\b`).ReplaceAll(line, []byte("host"))
	}
	return line
}

func mustMap(b []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}
