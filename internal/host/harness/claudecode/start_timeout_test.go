//go:build unix

package claudecode

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A CLI that never answers initialize fails the turn as one that did not start, with the end of
// what it printed and nothing secret from it, and is not left running.
func TestACLIThatNeverAnswersInitializeDidNotStart(t *testing.T) {
	was := initializeWait
	initializeWait = 500 * time.Millisecond
	t.Cleanup(func() { initializeWait = was })

	r := newCLIRig(t, "FAKE_CLAUDE_HANG_INIT=1")
	id := "ses-hang"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "hello"})
	s := r.until(id, "the turn to fail", func(s *session.Session) bool { return s.ActiveTurnID == nil && s.LastError != nil })
	f := s.LastError
	if f.Class != session.FailureStart {
		t.Fatalf("class = %q, message = %q", f.Class, f.Message)
	}
	if !strings.HasPrefix(f.Message, "Claude Code did not start within 500ms, 2 times. Send the message again to retry.") {
		t.Fatalf("message = %q", f.Message)
	}
	if !strings.HasSuffix(f.Message, "It last printed:\nChecking for updates\nANTHROPIC_API_KEY=[redacted]\nStarting MCP server slow-one") {
		t.Fatalf("message = %q", f.Message)
	}
	if strings.Contains(f.Message, "sk-ant") || strings.Contains(f.Message, "\x1b") {
		t.Fatalf("message leaks: %q", f.Message)
	}

	// The adapter's own error says the same, for any caller.
	_, err := r.a.Open(r.ctx, session.Session{ID: "ses-direct", Cwd: filepath.Join(filepath.Dir(r.log), "work"), Mode: session.ModeAsk})
	var timeout *session.StartTimeout
	if !errors.As(err, &timeout) || timeout.Harness != "Claude Code" || timeout.Wait != initializeWait {
		t.Fatalf("err = %#v", err)
	}
}
