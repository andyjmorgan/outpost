package main

import "testing"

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
