package claudecode

import (
	"encoding/json"
	"errors"
	"regexp"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

var _ session.ChildMessenger = (*Adapter)(nil)

// agentIDRE is the shape of the ids the CLI gives its agents. Anything else is not put in a
// message to the parent.
var agentIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// agentCard is the native agent a stored Agent card stands for.
func agentCard(item *session.Item) (title, id string, err error) {
	var card struct {
		Title   string `json:"title"`
		AgentID string `json:"agentId"`
	}
	if err := json.Unmarshal(item.Body, &card); err != nil {
		return "", "", err
	}
	if !agentIDRE.MatchString(card.AgentID) {
		return "", "", errors.New("this agent has no id to send to yet")
	}
	return card.Title, card.AgentID, nil
}

// ChildRoute: the CLI takes no message for one of its agents from a client, so the parent is
// asked to pass it on with SendMessage, which reaches the agent mid-task and resumes it once
// finished.
func (a *Adapter) ChildRoute(item *session.Item, _ session.Runtime) (string, error) {
	if _, _, err := agentCard(item); err != nil {
		return "", err
	}
	return session.ChildParent, nil
}

func (a *Adapter) ChildRelay(item *session.Item, text string) (string, error) {
	title, id, err := agentCard(item)
	if err != nil {
		return "", err
	}
	return session.RelayRequest(title, "agent ID "+id, "SendMessage", text), nil
}
