// Package tools keeps the coding CLIs on a machine up to date: it runs each one's own updater
// when a client asks, and reports the version before and after.
package tools

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// MethodUpdate asks the machine to update one of its CLIs.
const MethodUpdate = "tools.update"

// Each CLI updates itself; this only knows which command to run.
var updaters = map[string][]string{
	"claude": {"claude", "update"},
	"codex":  {"codex", "update"},
}

// Service runs updates, one at a time per tool.
type Service struct {
	// Env is the environment the CLIs run in (the user's login environment).
	Env func() []string
	// Refresh is told a tool's version after an update, so host.info reports it.
	Refresh func(tool, version string)
	// Timeout bounds one update (default 5 minutes).
	Timeout time.Duration

	mu      sync.Mutex
	running map[string]bool
}

// Result is what an update did.
type Result struct {
	Tool    string `json:"tool"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Changed bool   `json:"changed"`
	// The end of what the updater printed.
	Output string `json:"output"`
}

func (s *Service) Register(r *rpc.Router) {
	r.Handle(MethodUpdate, rpc.Typed(func(c *rpc.Call, p *struct {
		Tool string `json:"tool"`
	}) (any, error) {
		return s.Update(c.Ctx, p.Tool)
	}), false)
}

// Update runs the tool's own updater. A session already running keeps the version it started
// with; the next one to start gets the new one.
func (s *Service) Update(ctx context.Context, tool string) (*Result, error) {
	argv := updaters[tool]
	if argv == nil {
		return nil, wire.Errorf(wire.CodeBadParams, "there is no updater for %q", tool)
	}
	env := s.Env()
	path := hostenv.LookPath(env, argv[0])
	if path == "" {
		return nil, wire.Errorf(wire.CodeNotFound, "%s is not installed on this machine", tool)
	}
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[tool] {
		s.mu.Unlock()
		return nil, wire.Errorf(wire.CodeConflict, "%s is already being updated", tool)
	}
	s.running[tool] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, tool)
		s.mu.Unlock()
	}()

	res := &Result{Tool: tool, Before: hostenv.Version(env, argv[0])}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	// The update carries on if the client that asked goes away: half an update is worse.
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	cmd := exec.CommandContext(run, path, argv[1:]...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	out, err := cmd.CombinedOutput()
	if len(out) > 8192 {
		out = out[len(out)-8192:]
	}
	res.Output = string(out)
	res.After = hostenv.Version(env, argv[0])
	res.Changed = res.After != "" && res.After != res.Before
	if s.Refresh != nil && res.After != "" {
		s.Refresh(tool, res.After)
	}
	if err != nil && !res.Changed {
		if run.Err() != nil {
			return nil, wire.Errorf(wire.CodeAgentError, "updating %s took too long and was stopped", tool)
		}
		return nil, wire.Errorf(wire.CodeAgentError, "%s could not update itself: %s", tool, lastLine(res.Output, err.Error()))
	}
	return res, nil
}

func lastLine(out, fallback string) string {
	end := len(out)
	for end > 0 && (out[end-1] == '\n' || out[end-1] == '\r' || out[end-1] == ' ') {
		end--
	}
	start := end
	for start > 0 && out[start-1] != '\n' {
		start--
	}
	if start == end {
		return fallback
	}
	return out[start:end]
}
