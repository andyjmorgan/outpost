package main

import (
	"strings"
	"testing"
	"time"
)

func TestOneAgentForAStateDirectory(t *testing.T) {
	dir := t.TempDir()
	release, err := claimInstance(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claimInstance(dir, 300*time.Millisecond); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("a second agent claimed the directory: %v", err)
	}
	// Another state directory is another agent.
	other, err := claimInstance(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("an agent of another directory was refused: %v", err)
	}
	other()
	// A starting agent waits for the one before it to let go.
	go func() { time.Sleep(300 * time.Millisecond); release() }()
	next, err := claimInstance(dir, 5*time.Second)
	if err != nil {
		t.Fatalf("the next agent did not get the directory once it was free: %v", err)
	}
	next()
}
