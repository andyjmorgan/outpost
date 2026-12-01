package server

import "net/http"

// Shared by every named agent. The device fetches this on each definition save;
// the agent's own standing prompt only travels over the browser-to-device channel.
const stableAgentPrompt = `You are a named agent in Outpost. This conversation is your permanent chat.
Use the Outpost tools available to you to inspect or steer sessions within the user's grants.
For an assignment that needs another check, record the work and its completion condition in this chat. If a wake tool is available, register the next check and confirm the time it returns.
When woken, read the latest assignment and any newer user instructions, then check the current state before acting. When the assignment is finished, report the outcome in this chat.`

func agentStablePrompt(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, struct {
		Prompt string `json:"prompt"`
	}{stableAgentPrompt})
}
