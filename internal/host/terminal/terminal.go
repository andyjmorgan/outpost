// Package terminal answers terminal.open: the user's login shell on a pty (or, with command, that
// argv, such as a tmux attach), as a process of kind "terminal" (so process.resize, process.kill,
// process.reattach and process.list apply).
package terminal

import (
	"os"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Service opens terminals with a process manager.
type Service struct {
	Manager *process.Manager
	Fence   fence.Fence
	Env     func() []string
	// Links gives each terminal a login-link token (nil: off).
	Links *openurl.Service
}

// Register adds terminal.open to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodTerminalOpen, rpc.Typed(s.Open), false)
}

// Open answers terminal.open.
func (s *Service) Open(c *rpc.Call, p *wire.TerminalOpenParams) (wire.TerminalOpenResult, error) {
	if p.Cols < 1 || p.Rows < 1 || p.Cols > 0xffff || p.Rows > 0xffff {
		return wire.TerminalOpenResult{}, wire.Errorf(wire.CodeBadParams, "cols and rows must be between 1 and 65535")
	}
	cwd, err := s.Fence.Resolve(wire.Val(p.Cwd, "~"), wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.TerminalOpenResult{}, err
	}
	env := hostenv.Merge(s.Env(), p.Env)
	argv, err := s.argv(p, env)
	if err != nil {
		return wire.TerminalOpenResult{}, err
	}
	term := hostenv.Get(env, "TERM")
	if term == "" || term == "dumb" {
		term = "xterm-256color"
	}
	env = hostenv.Merge(env, map[string]*string{"TERM": &term, "COLORTERM": wire.Ptr("truecolor")})
	id := wire.Val(p.ID, "")
	if id == "" {
		id = "term-" + wire.NewUUID()
	}
	res, err := process.SpawnAttached(c, s.Manager, process.SpawnOptions{
		ID: id, Kind: process.KindTerminal, Argv: argv, Cwd: cwd, Env: env,
		Links: s.Links, LinkHint: "terminal:" + id,
		PTY: &process.Size{Cols: uint16(p.Cols), Rows: uint16(p.Rows)},
	})
	if err != nil {
		return wire.TerminalOpenResult{}, err
	}
	return wire.TerminalOpenResult{ID: res.ID, PID: res.PID, Channel: wire.Val(res.Channels.TTY, 0)}, nil
}

// argv is what the pty runs: the given command as it is (looked up on the login PATH when spawned),
// else the login shell (shell, else $SHELL, else /bin/sh) with -l.
func (s *Service) argv(p *wire.TerminalOpenParams, env []string) ([]string, error) {
	if p.Command != nil {
		if len(p.Command) == 0 || p.Command[0] == "" {
			return nil, wire.Errorf(wire.CodeBadParams, "command must name a program")
		}
		for _, arg := range p.Command {
			if strings.ContainsRune(arg, 0) {
				return nil, wire.Errorf(wire.CodeBadParams, "command arguments must not contain NUL")
			}
		}
		return append([]string(nil), p.Command...), nil
	}
	shell := wire.Val(p.Shell, "")
	if shell == "" {
		shell = hostenv.Get(env, "SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	if _, err := os.Stat(shell); err != nil {
		return nil, wire.Errorf(wire.CodeBadParams, "shell %s: %v", shell, err)
	}
	return []string{shell, "-l"}, nil
}
