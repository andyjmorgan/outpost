package session

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type ComposerCommand = wire.ComposerCommand

type commandSource interface {
	ComposerCommands() ([]ComposerCommand, error)
	HasSlashCommand(string) bool
}

func (s *Service) composerCommands(ctx context.Context, id string) ([]ComposerCommand, error) {
	l := s.session(id)
	l.mu.Lock()
	sess, err := s.store.Session(ctx, id)
	var rt Runtime
	if err == nil {
		switch {
		case sess == nil:
			err = errf("not_found", "no such session")
		case sess.Preparation != nil:
			err = errf("conflict", "the worktree is still being prepared")
		default:
			rt, err = s.ensureRuntime(ctx, l, sess, "")
		}
	}
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	source, ok := rt.(commandSource)
	if !ok {
		return []ComposerCommand{}, nil
	}
	commands, err := source.ComposerCommands()
	if err != nil {
		return nil, err
	}
	list := make([]ComposerCommand, 0, len(commands))
	seen := map[string]bool{}
	for _, c := range commands {
		if len(c.Token) < 2 || strings.IndexFunc(c.Token, unicode.IsSpace) >= 0 || seen[c.Token] {
			continue
		}
		seen[c.Token] = true
		list = append(list, c)
	}
	slices.SortStableFunc(list, func(a, b ComposerCommand) int { return strings.Compare(a.Token, b.Token) })
	return list, nil
}

// A command needs a turn of its own. Ask the running harness about the leading token
// so ordinary text (including paths and Codex skill mentions) keeps its delivery policy.
func commandTurn(rt Runtime, in TurnInput) bool {
	if len(in.Images) != 0 || !strings.HasPrefix(strings.TrimSpace(in.Text), "/") {
		return false
	}
	source, ok := rt.(commandSource)
	return ok && source.HasSlashCommand(strings.Fields(in.Text)[0])
}

func HasCommand(commands []ComposerCommand, token string) bool {
	return slices.ContainsFunc(commands, func(c ComposerCommand) bool { return c.Token == token })
}
