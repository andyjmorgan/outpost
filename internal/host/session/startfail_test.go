package session

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAStartTimeoutIsAStartFailure(t *testing.T) {
	err := fmt.Errorf("opening: %w", &StartTimeout{Harness: "Claude Code", Wait: 60 * time.Second, Output: "Checking for updates…"})
	var f *Failure
	if !errors.As(err, &f) || f.Class != FailureStart {
		t.Fatalf("failure = %+v", f)
	}
	want := "Claude Code did not start within 60 seconds. Send the message again to retry.\n\nIt last printed:\nChecking for updates…"
	if f.Message != want {
		t.Fatalf("message = %q", f.Message)
	}
	if again := (&StartTimeout{Harness: "Codex", Wait: 90 * time.Second, Tries: 2}).Failure().Message; again != "Codex did not start within 90 seconds, 2 times. Send the message again to retry." {
		t.Fatalf("message = %q", again)
	}
}

func TestStartOutputIsShortAndHidesSecrets(t *testing.T) {
	// Only the last lines, and no more than startOutputMax bytes, starting on a whole line.
	var long []string
	for i := range 40 {
		long = append(long, fmt.Sprintf("line %02d %s", i, strings.Repeat("x", 50)))
	}
	got := StartOutput(strings.Join(long, "\n") + "\n\n")
	if len(got) > startOutputMax || !strings.HasPrefix(got, "line 3") || !strings.HasSuffix(got, "line 39 "+strings.Repeat("x", 50)) {
		t.Fatalf("tail = %q", got)
	}
	// One line too long for the cap is cut on a character, and says so.
	got = StartOutput(strings.Repeat("é", 400))
	if len(got) > startOutputMax+len("…") || !strings.HasPrefix(got, "…é") {
		t.Fatalf("tail = %q", got)
	}
	// Spinners and colours are dropped.
	if got := StartOutput("\x1b[32m⠋ Starting\x1b[0m\r\nready?\x07"); got != "⠋ Starting\nready?" {
		t.Fatalf("tail = %q", got)
	}

	for in, want := range map[string]string{
		"ANTHROPIC_API_KEY=sk-ant-api03-abcdefghijklmnop":                            "ANTHROPIC_API_KEY=[redacted]",
		`{"access_token": "abc.def.ghi"}`:                                            `{"access_token": "[redacted]"}`,
		"password: hunter2":                                                          "password: [redacted]",
		"Authorization: Bearer abcdefghijklmnopqrstuvwx":                             "Authorization: [redacted]",
		"sent Bearer abcdefghijklmnopqrstuvwx to the server":                         "sent Bearer [redacted] to the server",
		"fetching https://me:s3cret@example.com/x":                                   "fetching https://[redacted]@example.com/x",
		"using key sk-proj-abcdefghijklmnop for openai":                              "using key [redacted] for openai",
		"gh token ghp_abcdefghijklmnopqrstuvwxyz0123456789":                          "gh token [redacted]",
		"id eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJl":                   "id [redacted]",
		"cache 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 hit": "cache [redacted] hit",
		"Starting MCP server github (npx -y @modelcontextprotocol/server-github)":    "Starting MCP server github (npx -y @modelcontextprotocol/server-github)",
		"Claude Code v2.1.300: checking for updates":                                 "Claude Code v2.1.300: checking for updates",
	} {
		if got := StartOutput(in); got != want {
			t.Errorf("StartOutput(%q) = %q, want %q", in, got, want)
		}
	}
}
