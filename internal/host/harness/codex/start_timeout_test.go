//go:build unix

package codex

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// An app-server that never answers initialize, or never opens the conversation (where its MCP
// servers start), did not start: the turn says so, with the end of what it printed.
func TestAnAppServerThatNeverAnswersDidNotStart(t *testing.T) {
	init, open := initializeWait, openWait
	initializeWait, openWait = 500*time.Millisecond, 700*time.Millisecond
	t.Cleanup(func() { initializeWait, openWait = init, open })

	for method, wait := range map[string]time.Duration{"initialize": initializeWait, "thread/start": openWait} {
		t.Run(method, func(t *testing.T) {
			r := newCLIRig(t, "FAKE_CODEX_HANG="+method)
			id := "ses-hang"
			r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": "hello"})
			s := r.until(id, "the turn to fail", func(s *session.Session) bool { return s.ActiveTurnID == nil && s.LastError != nil })
			f := s.LastError
			want := "Codex did not start within " + wait.String() + ", 2 times. Send the message again to retry.\n\nIt last printed:\nloading config\nOPENAI_API_KEY=[redacted]\nstarting MCP server slow-one"
			if f.Class != session.FailureStart || f.Message != want {
				t.Fatalf("failure = %q: %q", f.Class, f.Message)
			}

			_, err := r.a.Open(r.ctx, session.Session{ID: "ses-direct", Cwd: r.cwd, Mode: session.ModeAsk})
			var timeout *session.StartTimeout
			if !errors.As(err, &timeout) || timeout.Harness != "Codex" || timeout.Wait != wait || strings.Contains(err.Error(), "sk-proj") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
