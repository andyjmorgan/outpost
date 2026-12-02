package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/config"
)

func TestConfigWireLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OUTPOST_CONFIG_DIR", dir)
	path := filepath.Join(dir, config.SettingsFile)
	if err := cmdConfig([]string{"--wire-log"}); err != nil {
		t.Fatal(err)
	}
	if enabled, err := config.WireLog(dir, false); !enabled || err != nil {
		t.Fatalf("wireLog = %t, %v", enabled, err)
	}
	if err := os.WriteFile(path, []byte(`{"future":[1,2],"wireLog":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig([]string{"--wire-log=false"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	var saved struct {
		Future []int
	}
	if err != nil || json.Unmarshal(data, &saved) != nil || len(saved.Future) != 2 {
		t.Fatalf("lost other settings: %q, %v", data, err)
	}
	if enabled, err := config.WireLog(dir, true); enabled || err != nil {
		t.Fatalf("wireLog = %t, %v", enabled, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig([]string{"--wire-log=true"}); err == nil {
		t.Fatal("overwrote a malformed file")
	}
}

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
