package server

import (
	"net/http"

	"github.com/andyjmorgan/outpost/internal/agentprompt"
)

// agentStablePrompt serves the shared prompt to host agents from before it was compiled into
// them. A current host never asks: it would be taking its agents' instructions from the relay.
func agentStablePrompt(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, struct {
		Prompt string `json:"prompt"`
	}{agentprompt.Stable})
}
