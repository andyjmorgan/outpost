package claudecode

import (
	"encoding/json"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

type cliCommand struct {
	Name, Description, ArgumentHint string
}

func claudeCommands(commands []cliCommand) []session.ComposerCommand {
	list := make([]session.ComposerCommand, 0, len(commands))
	for _, c := range commands {
		list = append(list, session.ComposerCommand{Token: "/" + c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint})
	}
	return list
}

func (rt *runtime) initCommands(raw json.RawMessage) {
	var init struct{ Commands []cliCommand }
	if json.Unmarshal(raw, &init) != nil || init.Commands == nil {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	// A plugin may have reported a newer inventory before the initialize caller woke up.
	if !rt.tr.commandsChanged {
		rt.tr.commands = claudeCommands(init.Commands)
	}
}

func (rt *runtime) ComposerCommands() ([]session.ComposerCommand, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.tr.commands, nil // snapshots are replaced as a whole
}

func (rt *runtime) HasSlashCommand(token string) bool {
	list, _ := rt.ComposerCommands()
	return session.HasCommand(list, token)
}
