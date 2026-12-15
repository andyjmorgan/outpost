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
	var commands []ComposerCommand
	if source, ok := rt.(commandSource); ok {
		commands, err = source.ComposerCommands()
		if err != nil {
			return nil, err
		}
	}
	list := make([]ComposerCommand, 0, len(commands)+1)
	seen := map[string]bool{}
	if s.offersHandoff(sess) {
		list = append(list, ComposerCommand{Token: handoffToken, ArgumentHint: "<machine>", Description: "Push this branch and continue in a new session on another machine"})
		seen[handoffToken] = true
	}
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
func (s *Service) commandTurn(rt Runtime, in TurnInput) bool {
	if handoffRequested(in.Text) && s.MigrationEnabled() {
		return true
	}
	if len(in.Images) != 0 || !strings.HasPrefix(strings.TrimSpace(in.Text), "/") {
		return false
	}
	source, ok := rt.(commandSource)
	return ok && source.HasSlashCommand(strings.Fields(in.Text)[0])
}

func HasCommand(commands []ComposerCommand, token string) bool {
	return slices.ContainsFunc(commands, func(c ComposerCommand) bool { return c.Token == token })
}
