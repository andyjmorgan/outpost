//go:build unix

package acp

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// silent is the stand-in flavour with an agent that keeps its output open and answers nothing.
type silent struct{ fake }

func (silent) Command(ctx context.Context, _ session.Session) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "exec sleep 3600")
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// An agent that never answers initialize did not start: the turn says so, naming the CLI.
func TestAnAgentThatNeverAnswersDidNotStart(t *testing.T) {
	was := OpenWait
	OpenWait = 300 * time.Millisecond
	t.Cleanup(func() { OpenWait = was })

	_, err := Open(t.Context(), Config{Name: "Fake", CLI: "Fake CLI"}, &silent{}, session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	var f *session.Failure
	if !errors.As(err, &f) || f.Class != session.FailureStart || f.Message != "Fake CLI did not start within 300ms. Send the message again to retry." {
		t.Fatalf("err = %v", err)
	}
}
