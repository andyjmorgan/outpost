package main

import (
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

func TestStablePromptURL(t *testing.T) {
	for socket, want := range map[string]string{
		"wss://outpost.test/team/api/v1/hosts/connect?ticket=ignore": "https://outpost.test/team/api/v1/agents/stable-prompt",
		"ws://127.0.0.1:8080/ws":                                     "http://127.0.0.1:8080/api/v1/agents/stable-prompt",
	} {
		got, err := stablePromptURL(socket)
		if err != nil || got != want {
			t.Errorf("stablePromptURL(%q) = %q, %v; want %q", socket, got, err, want)
		}
	}
}

func TestRestartCheck(t *testing.T) {
	var warn strings.Builder
	if err := restartCheck(update.Hold{}, false, &warn); err != nil || warn.Len() != 0 {
		t.Fatalf("nothing running: %v, %q", err, warn.String())
	}
	if err := restartCheck(update.Hold{Turns: 2}, false, &warn); err != nil || !strings.Contains(warn.String(), "2 turns running") {
		t.Fatalf("running turns only warn: %v, %q", err, warn.String())
	}
	warn.Reset()
	err := restartCheck(update.Hold{NeedYou: 1}, false, &warn)
	if err == nil || !strings.Contains(err.Error(), "1 session needs you") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("a session waiting on you needs --force: %v", err)
	}
	if err := restartCheck(update.Hold{NeedYou: 1}, true, &warn); err != nil || !strings.Contains(warn.String(), "interrupted") {
		t.Fatalf("--force goes ahead with a warning: %v, %q", err, warn.String())
	}
}

func TestStatusSaysWhatAnUpdateWaitsFor(t *testing.T) {
	got := waitingNote(&update.State{Waiting: "2 sessions need you", WaitingFor: "v0.1.250"})
	if got != "waiting — 2 sessions need you (v0.1.250 goes in after); " {
		t.Fatalf("waitingNote = %q", got)
	}
	if waitingNote(&update.State{}) != "" || waitingNote(nil) != "" {
		t.Fatal("a note with nothing to wait for")
	}
}
