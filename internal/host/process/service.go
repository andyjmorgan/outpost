package process

import (
	"encoding/base64"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Service answers process.* with a Manager.
type Service struct {
	Manager *Manager
	Fence   fence.Fence
	// Env is the base environment of every child (the login environment).
	Env func() []string
	// Links gives each child a login-link token (nil: off).
	Links *openurl.Service
}

// Register adds the process.* methods to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodProcessSpawn, rpc.Typed(s.Spawn), false)
	// Input and resizes keep their arrival order.
	r.Handle(wire.MethodProcessStdin, rpc.Typed(s.Stdin), true)
	r.Handle(wire.MethodProcessStdinClose, rpc.Typed(s.StdinClose), true)
	r.Handle(wire.MethodProcessResize, rpc.Typed(s.Resize), true)
	r.Handle(wire.MethodProcessKill, rpc.Typed(s.Kill), false)
	r.Handle(wire.MethodProcessReattach, rpc.Typed(s.Reattach), false)
	r.Handle(wire.MethodProcessList, rpc.Typed(s.List), false)
}

// Spawn answers process.spawn.
func (s *Service) Spawn(c *rpc.Call, p *wire.ProcessSpawnParams) (wire.ProcessSpawnResult, error) {
	if err := rpc.Require("id", p.ID, "argv", p.Argv); err != nil {
		return wire.ProcessSpawnResult{}, err
	}
	cwd, err := s.Fence.Resolve(wire.Val(p.Cwd, "~"), wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.ProcessSpawnResult{}, err
	}
	opts := SpawnOptions{ID: p.ID, Argv: p.Argv, Cwd: cwd, Stdin: wire.Val(p.Stdin, false)}
	opts.Links, opts.LinkHint = s.Links, "process:"+p.ID
	env := hostenv.Merge(s.Env(), p.Env)
	if p.Pty != nil {
		if p.Pty.Cols < 1 || p.Pty.Rows < 1 {
			return wire.ProcessSpawnResult{}, wire.Errorf(wire.CodeBadParams, "pty needs cols and rows")
		}
		opts.PTY = &Size{Cols: uint16(p.Pty.Cols), Rows: uint16(p.Pty.Rows)}
		env = hostenv.Merge(env, map[string]*string{"TERM": wire.Ptr(wire.Val(p.Pty.Term, "xterm-256color"))})
	}
	opts.Env = env
	return SpawnAttached(c, s.Manager, opts)
}

// SpawnAttached starts a process and attaches it to the call's connection; its output starts
// once the answer is sent. claude.spawn and terminal.open go through here too.
func SpawnAttached(c *rpc.Call, m *Manager, opts SpawnOptions) (wire.ProcessSpawnResult, error) {
	// The child's login-link token goes in last, so no caller env replaces it; the agent revokes
	// it when the process exits (Manager.OnExit in the agent).
	token := opts.Links.Mint(opts.LinkHint)
	opts.Env = hostenv.Merge(opts.Env, openurl.TokenEnv(token))
	proc, err := m.Spawn(opts)
	if err != nil {
		opts.Links.Revoke(token)
		return wire.ProcessSpawnResult{}, err
	}
	opts.Links.Bind(token, proc.PID)
	att, err := proc.Attach(c.Mux, nil)
	if err != nil {
		// The socket went between spawn and attach: the process runs on, reattachable.
		return wire.ProcessSpawnResult{}, err
	}
	c.After(att.Start)
	return wire.ProcessSpawnResult{ID: proc.ID, PID: int64(proc.PID), Channels: att.Channels()}, nil
}

// Stdin answers process.stdin.
func (s *Service) Stdin(_ *rpc.Call, p *wire.ProcessStdinParams) (wire.ProcessStdinResult, error) {
	proc, err := s.Manager.Get(p.ID)
	if err != nil {
		return wire.ProcessStdinResult{}, err
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return wire.ProcessStdinResult{}, wire.Errorf(wire.CodeBadParams, "data must be base64")
	}
	applied, pos, err := proc.WriteStdin(data, p.Offset)
	if err != nil {
		return wire.ProcessStdinResult{}, err
	}
	if wire.Val(p.EOF, false) {
		if err := proc.CloseStdin(); err != nil {
			return wire.ProcessStdinResult{}, err
		}
	}
	return wire.ProcessStdinResult{Applied: int64(applied), Offset: pos}, nil
}

// StdinClose answers process.stdin.close.
func (s *Service) StdinClose(_ *rpc.Call, p *wire.ProcessRef) (wire.OkResult, error) {
	proc, err := s.Manager.Get(p.ID)
	if err != nil {
		return wire.OkResult{}, err
	}
	if err := proc.CloseStdin(); err != nil {
		return wire.OkResult{}, err
	}
	return wire.OkResult{Ok: true}, nil
}

// Resize answers process.resize.
func (s *Service) Resize(_ *rpc.Call, p *wire.ProcessResizeParams) (wire.OkResult, error) {
	proc, err := s.Manager.Get(p.ID)
	if err != nil {
		return wire.OkResult{}, err
	}
	if p.Cols < 1 || p.Rows < 1 || p.Cols > 0xffff || p.Rows > 0xffff {
		return wire.OkResult{}, wire.Errorf(wire.CodeBadParams, "cols and rows must be between 1 and 65535")
	}
	if err := proc.Resize(uint16(p.Cols), uint16(p.Rows)); err != nil {
		return wire.OkResult{}, err
	}
	return wire.OkResult{Ok: true}, nil
}

// Kill answers process.kill.
func (s *Service) Kill(_ *rpc.Call, p *wire.ProcessKillParams) (wire.OkResult, error) {
	proc, err := s.Manager.Get(p.ID)
	if err != nil {
		return wire.OkResult{}, err
	}
	sig, err := ParseSignal(wire.Val(p.Signal, ""))
	if err != nil {
		return wire.OkResult{}, err
	}
	if err := proc.Signal(sig); err != nil {
		return wire.OkResult{}, err
	}
	return wire.OkResult{Ok: true}, nil
}

// Reattach answers process.reattach.
func (s *Service) Reattach(c *rpc.Call, p *wire.ProcessReattachParams) (wire.ProcessReattachResult, error) {
	proc, err := s.Manager.Get(p.ID)
	if err != nil {
		return wire.ProcessReattachResult{}, err
	}
	att, err := proc.Attach(c.Mux, p.Offsets)
	if err != nil {
		return wire.ProcessReattachResult{}, err
	}
	c.After(att.Start)
	res := wire.ProcessReattachResult{ID: proc.ID, PID: int64(proc.PID), Running: proc.Running(),
		Channels: att.Channels(), Offsets: att.Offsets()}
	if code, _, exited := proc.ExitStatus(); exited {
		res.ExitCode = wire.Ptr(int64(code))
	}
	return res, nil
}

// List answers process.list.
func (s *Service) List(_ *rpc.Call, _ *struct{}) (wire.ProcessListResult, error) {
	out := wire.ProcessListResult{Processes: []wire.ProcessInfo{}}
	for _, p := range s.Manager.List() {
		out.Processes = append(out.Processes, p.Info())
	}
	return out, nil
}
