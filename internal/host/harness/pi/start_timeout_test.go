//go:build unix

package pi

import (
	"errors"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A Pi that never says which conversation it opened did not start: the turn says so, with the
// end of what it printed and nothing secret from it.
func TestAPiThatNeverAnswersDidNotStart(t *testing.T) {
	was := openWait
	openWait = 500 * time.Millisecond
	t.Cleanup(func() { openWait = was })

	a, _ := fake(t, "FAKE_PI_HANG=1")
	_, err := a.Open(t.Context(), session.Session{Cwd: t.TempDir(), Mode: session.ModeAsk})
	var f *session.Failure
	want := "Pi did not start within 500ms. Send the message again to retry.\n\nIt last printed:\nLoading extensions\nPI_API_KEY=[redacted]\nWaiting for provider"
	if !errors.As(err, &f) || f.Class != session.FailureStart || f.Message != want {
		t.Fatalf("err = %v", err)
	}
}
