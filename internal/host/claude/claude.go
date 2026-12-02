// Package claude answers claude.spawn and claude.sessions.*: the Claude Code CLI in stream-json
// mode as a process with stdin (the client speaks the SDK protocol on its channels), and
// the session registry. The host's Claude login is the identity: API keys and tokens in the
// login environment never reach the CLI; a gateway, when given, adds only its base URL and an
// identity header.
package claude

import (
	"encoding/json"
	"log"
	"os"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/registry"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// KindClaude is the process kind of a claude.spawn child.
const KindClaude = "claude"

// Removed from the CLI's environment: the host login is the identity.
var stripped = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDECODE"}

// Service holds the registry and the process manager.
type Service struct {
	Manager  *process.Manager
	Registry *registry.Registry
	Fence    fence.Fence
	Env      func() []string
	// Binary is the CLI (default "claude", looked up on the login PATH).
	Binary string
	// Links gives each CLI a login-link token (nil: off).
	Links *openurl.Service
}

// Register adds claude.* to r and hooks process exits into the registry.
func (s *Service) Register(r *rpc.Router) {
	s.Manager.OnExit(func(p *process.Process) {
		if p.Kind == KindClaude {
			s.Registry.OnExit(p.ID, p.Ring(process.Stdout).End())
		}
	})
	r.Handle(wire.MethodClaudeSpawn, rpc.Typed(s.Spawn), false)
	r.Handle(wire.MethodClaudeSessionsList, rpc.Typed(s.List), false)
	r.Handle(wire.MethodClaudeSessionsGet, rpc.Typed(s.Get), false)
	r.Handle(wire.MethodClaudeSessionsUpdate, s.Update, false)
	r.Handle(wire.MethodClaudeSessionsHostList, rpc.Typed(s.HostList), false)
	r.Handle(wire.MethodClaudeSessionsImport, rpc.Typed(s.Import), false)
	r.Handle(wire.MethodClaudeSessionsHistory, rpc.Typed(s.History), false)
	r.Handle(wire.MethodClaudeSessionsAgentHistory, rpc.Typed(func(_ *rpc.Call, p *wire.ClaudeAgentHistoryParams) (wire.ClaudeHistoryResult, error) {
		limit := wire.Val(p.Limit, registry.HistoryLimit)
		if limit < 1 {
			return wire.ClaudeHistoryResult{}, wire.Errorf(wire.CodeBadParams, "limit must be a positive integer")
		}
		return s.Registry.AgentHistory(p.SessionID, p.AgentID, int(min(limit, registry.HistoryMax)), wire.Val(p.Before, ""))
	}), false)
	r.Handle(wire.MethodClaudeSessionsRemove, rpc.Typed(s.Remove), false)
}

// Remove answers claude.sessions.remove.
func (s *Service) Remove(_ *rpc.Call, p *wire.ClaudeRemoveParams) (wire.ClaudeRemoveResult, error) {
	removed, deleted, err := s.Registry.Remove(p.SessionID, wire.Val(p.DeleteTranscript, false))
	return wire.ClaudeRemoveResult{Removed: removed, TranscriptDeleted: deleted}, err
}

// Argv is the CLI command line for a spawn.
func Argv(binary string, p *wire.ClaudeSpawnParams, sessionID string) []string {
	argv := []string{binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-prompt-tool", "stdio"}
	if wire.Val(p.Resume, false) {
		argv = append(argv, "--resume", sessionID)
	} else {
		argv = append(argv, "--session-id", sessionID)
	}
	if m := wire.Val(p.Model, ""); m != "" {
		argv = append(argv, "--model", m)
	}
	if m := wire.Val(p.PermissionMode, ""); m != "" {
		argv = append(argv, "--permission-mode", m)
	}
	if SkipPermissions(p) {
		argv = append(argv, "--dangerously-skip-permissions")
	}
	if wire.Val(p.IncludePartialMessages, false) {
		argv = append(argv, "--include-partial-messages")
	}
	return argv
}

// SkipPermissions is whether the CLI starts with --dangerously-skip-permissions: as asked, or,
// when not asked, exactly when the permission mode is bypassPermissions (the CLI refuses to switch
// a running session to bypassPermissions without the flag).
func SkipPermissions(p *wire.ClaudeSpawnParams) bool {
	if p.DangerouslySkipPermissions != nil {
		return *p.DangerouslySkipPermissions
	}
	return wire.Val(p.PermissionMode, "") == "bypassPermissions"
}

// Env is the CLI's environment: the login environment without API keys and tokens, the
// caller's overrides, then the gateway's base URL and identity header (which win).
func Env(base []string, p *wire.ClaudeSpawnParams) ([]string, error) {
	over := map[string]*string{"CLAUDE_CODE_ENTRYPOINT": wire.Ptr("sdk-py")}
	for _, name := range stripped {
		over[name] = nil
	}
	env := hostenv.Merge(hostenv.Merge(base, over), p.Env)
	if g := p.Gateway; g != nil {
		if g.BaseURL == "" || g.IdentityHeader == "" || strings.ContainsAny(g.IdentityHeader, ":\r\n ") || strings.ContainsAny(g.IdentityValue, "\r\n") {
			return nil, wire.Errorf(wire.CodeBadParams, "gateway needs baseUrl, a header name and a single-line value")
		}
		gw := map[string]*string{
			"ANTHROPIC_BASE_URL":       wire.Ptr(g.BaseURL),
			"ANTHROPIC_CUSTOM_HEADERS": wire.Ptr(g.IdentityHeader + ": " + g.IdentityValue),
		}
		for _, name := range stripped {
			gw[name] = nil
		}
		env = hostenv.Merge(env, gw)
	} else {
		// Without a gateway, a caller's env must not smuggle a key back in either.
		strip := map[string]*string{}
		for _, name := range stripped {
			strip[name] = nil
		}
		env = hostenv.Merge(env, strip)
	}
	return env, nil
}

// Spawn answers claude.spawn.
func (s *Service) Spawn(c *rpc.Call, p *wire.ClaudeSpawnParams) (wire.ClaudeSpawnResult, error) {
	if err := rpc.Require("cwd", p.Cwd); err != nil {
		return wire.ClaudeSpawnResult{}, err
	}
	cwd, err := s.Fence.Resolve(p.Cwd, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.ClaudeSpawnResult{}, err
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeBadParams, "cwd %s is not a directory on this host", cwd)
	}
	resume := wire.Val(p.Resume, false)
	id := wire.Val(p.SessionID, "")
	if id == "" {
		if resume {
			return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeBadParams, "resume needs a sessionId")
		}
		id = wire.NewUUID()
	}
	if !registry.SessionID.MatchString(id) {
		return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeBadParams, "sessionId is not a Claude session id")
	}
	if pid, busy := s.Registry.Busy(id); busy {
		return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeConflict, "session %s is already running (process %s)", id, pid)
	}
	if _, inTerminal := s.Registry.HostLive()[id]; inTerminal {
		return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeConflict, "session %s is busy in a terminal; stop it first", id)
	}
	if resume && !s.Registry.HasTranscript(id) {
		// Claude Code writes the transcript on the first user message, so a session that never ran
		// a turn cannot be resumed ("No conversation found"): start it under its id instead.
		log.Printf("claude.spawn: session %s has no transcript yet; starting it with --session-id instead of --resume", id)
		fresh := *p
		fresh.Resume = wire.Ptr(false)
		p, resume = &fresh, false
	}
	env, err := Env(s.Env(), p)
	if err != nil {
		return wire.ClaudeSpawnResult{}, err
	}
	binary := s.Binary
	if binary == "" {
		binary = "claude"
	}
	if hostenv.LookPath(env, binary) == "" && !strings.Contains(binary, "/") {
		return wire.ClaudeSpawnResult{}, wire.Errorf(wire.CodeNotFound, "claude is not installed on this host (not on the login PATH)")
	}
	processID := wire.Val(p.ProcessID, "")
	if processID == "" {
		processID = "claude-" + id + "-" + wire.NewUUID()[:8]
	}
	res, err := process.SpawnAttached(c, s.Manager, process.SpawnOptions{
		ID: processID, Kind: KindClaude, Argv: Argv(binary, p, id), Cwd: cwd, Env: env, Stdin: true,
		// A login link this CLI (or anything it runs) opens is attributed to this session.
		Links: s.Links, LinkHint: "claude:" + id,
	})
	if err != nil {
		return wire.ClaudeSpawnResult{}, err
	}
	skip := SkipPermissions(p)
	s.Registry.OnSpawn(registry.Spawn{SessionID: id, Name: p.Name, Cwd: &cwd, Model: p.Model, PermissionMode: p.PermissionMode,
		Owner: p.Owner, DangerouslySkipPermissions: skip}, processID, int(res.PID))
	// A child that already exited (before OnSpawn saw it) is idle again.
	if proc, err := s.Manager.Get(processID); err == nil && !proc.Running() {
		s.Registry.OnExit(processID, proc.Ring(process.Stdout).End())
	}
	return wire.ClaudeSpawnResult{ProcessID: processID, SessionID: id, PID: res.PID, Channels: res.Channels,
		DangerouslySkipPermissions: skip, Resumed: resume}, nil
}

// List answers claude.sessions.list.
func (s *Service) List(_ *rpc.Call, _ *struct{}) (wire.ClaudeSessionsResult, error) {
	return wire.ClaudeSessionsResult{Sessions: s.Registry.List()}, nil
}

// Get answers claude.sessions.get.
func (s *Service) Get(_ *rpc.Call, p *wire.ClaudeSessionRef) (wire.ClaudeSessionResult, error) {
	sess, err := s.Registry.Get(p.SessionID)
	return wire.ClaudeSessionResult{Session: sess}, err
}

// Update answers claude.sessions.update (params read raw so a null clears a field).
func (s *Service) Update(c *rpc.Call) (any, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(c.Params, &raw); err != nil {
		return nil, wire.Errorf(wire.CodeBadParams, "params must be an object")
	}
	var id string
	if json.Unmarshal(raw["sessionId"], &id) != nil || id == "" {
		return nil, wire.Errorf(wire.CodeBadParams, "sessionId must be a non-empty string")
	}
	sess, err := s.Registry.Update(id, raw)
	if err != nil {
		return nil, err
	}
	return wire.ClaudeSessionResult{Session: sess}, nil
}

// HostList answers claude.sessions.hostList.
func (s *Service) HostList(_ *rpc.Call, p *wire.ClaudeHostListParams) (wire.ClaudeHostListResult, error) {
	limit := wire.Val(p.Limit, registry.HostListLimit)
	if limit < 1 {
		return wire.ClaudeHostListResult{}, wire.Errorf(wire.CodeBadParams, "limit must be a positive integer")
	}
	return wire.ClaudeHostListResult{Sessions: s.Registry.HostList(int(limit))}, nil
}

// Import answers claude.sessions.import.
func (s *Service) Import(_ *rpc.Call, p *wire.ClaudeImportParams) (wire.ClaudeSessionResult, error) {
	sess, err := s.Registry.Import(p.SessionID, p.Owner)
	return wire.ClaudeSessionResult{Session: sess}, err
}

// History answers claude.sessions.history.
func (s *Service) History(_ *rpc.Call, p *wire.ClaudeHistoryParams) (wire.ClaudeHistoryResult, error) {
	limit := wire.Val(p.Limit, registry.HistoryLimit)
	if limit < 1 {
		return wire.ClaudeHistoryResult{}, wire.Errorf(wire.CodeBadParams, "limit must be a positive integer")
	}
	return s.Registry.History(p.SessionID, int(min(limit, registry.HistoryMax)), wire.Val(p.Before, ""))
}
