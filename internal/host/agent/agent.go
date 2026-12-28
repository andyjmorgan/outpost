// Package agent assembles the host agent: the process manager (which outlives connections),
// the method router, and host.hello.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/claude"
	"github.com/andyjmorgan/outpost/internal/host/codex"
	codexcli "github.com/andyjmorgan/outpost/internal/host/harness/codex"
	"github.com/andyjmorgan/outpost/internal/host/registry"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/files"
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/harness/antigravity"
	"github.com/andyjmorgan/outpost/internal/host/harness/claudecode"
	"github.com/andyjmorgan/outpost/internal/host/harness/grok"
	"github.com/andyjmorgan/outpost/internal/host/harness/opencode"
	"github.com/andyjmorgan/outpost/internal/host/harness/pi"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/metrics"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/profiles"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/storeversion"
	"github.com/andyjmorgan/outpost/internal/host/terminal"
	"github.com/andyjmorgan/outpost/internal/host/tmux"
	"github.com/andyjmorgan/outpost/internal/host/tools"
	"github.com/andyjmorgan/outpost/internal/host/update"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Options configure an Agent.
type Options struct {
	DeviceID string
	Version  string
	// Home is the fence's root (default: the user's home directory).
	Home string
	// Env is the children's base environment (default: the login environment).
	Env func() []string
	// RefreshEnv captures Env's environment again (nil: it never changes). The look for a
	// missing agent CLI calls it, at most every refreshEvery, so one installed into a directory
	// the user's shell only now puts on PATH is found without a restart.
	RefreshEnv func()
	// DetectTools runs codex/claude/python3 --version for host.hello (off in tests).
	DetectTools bool
	// StateDir holds the agent's state: the Claude session registry
	// (<StateDir>/claude/sessions.json), the session store and the shape log. Empty keeps the
	// registry in memory and the session store in a temporary directory.
	StateDir string
	// WireLog saves session CLI messages in the machine's private state directory.
	WireLog bool
	MCPURL  string
	// LocalMCP is the command line a session's harness adds to reach outpost-local, or nil
	// while it is off. Set before sessions are recovered, so recovered agents get it too.
	LocalMCP       func() []string
	AgentMigration func() bool
	// PublicMCP says whether named agents also get the public Outpost MCP entry (nil: always).
	PublicMCP func() bool
	// TerminalIdle closes a terminal with no input or output for this long (0: the default 24 h,
	// negative: never).
	TerminalIdle time.Duration
	// OpenURLDir turns on login links: BROWSER and an xdg-open shim for every child, which send
	// the URL to this agent over <OpenURLDir>/open-url.sock (empty: off).
	OpenURLDir string
	// Binary is the agent's executable, which those shims run as `open-url`.
	Binary string
}

// probeEvery spaces out the looks for an agent CLI installed after startup.
var probeEvery = 10 * time.Second

// refreshEvery spaces out the login-shell runs those looks make to pick up a changed PATH.
var refreshEvery = time.Minute

// Agent is one agent run.
type Agent struct {
	opts        Options
	git         *gitops.Service
	instanceID  string
	startedAt   time.Time
	facts       hostenv.Facts
	Processes   *process.Manager
	Sessions    *registry.Registry
	codex       *codex.Service
	Metrics     *metrics.Service
	Router      *rpc.Router
	toolsMu     sync.Mutex // tools changes when a CLI is updated from a client
	tools       map[string]string
	profiles    map[string][]string
	probing     bool      // a background look for a missing CLI is running
	probedAt    time.Time // when the last one started
	refreshedAt time.Time // when one last captured the login environment again
	tempDir     string
	journal     *wireJournal
	stop        context.CancelFunc
	// OpenURL is the login-link service (nil when off).
	OpenURL *openurl.Service
	// Sessions2 owns coding sessions and serves the session contract (nil if its store could
	// not be opened).
	Sessions2 *session.Service
	// Catalog answers models.list and usage.read; a harness adds itself with Catalog.Add.
	Catalog *catalog.Service
	// Tools answers tools.check and tools.update, and updates CLIs by itself when set to.
	Tools *tools.Service
}

// New builds an agent.
func New(opts Options) *Agent {
	facts := hostenv.Host()
	if opts.Home == "" {
		opts.Home = facts.Home
	}
	if opts.Env == nil {
		login := &hostenv.Login{}
		opts.Env, opts.RefreshEnv = login.Env, login.Refresh
	}
	a := &Agent{opts: opts, instanceID: wire.NewUUID(), startedAt: time.Now().UTC(), facts: facts,
		Processes: process.NewManager(), Router: rpc.NewRouter(), tools: map[string]string{}}
	switch {
	case opts.TerminalIdle == 0:
		a.Processes.TerminalIdle = process.DefaultTerminalIdle
	case opts.TerminalIdle > 0:
		a.Processes.TerminalIdle = opts.TerminalIdle
	}
	if opts.OpenURLDir != "" && opts.Binary != "" {
		svc := &openurl.Service{Dir: opts.OpenURLDir, Binary: opts.Binary}
		if err := svc.Start(); err != nil {
			log.Printf("open-url: login links are off: %v", err)
		} else {
			a.OpenURL = svc
			opts.Env = svc.WrapEnv(opts.Env)
			a.opts.Env = opts.Env
			svc.Register(a.Router)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stop = cancel
	go a.Processes.RunIdleSweeper(ctx)
	// No client reaches the agent's own state through a path: it holds the machine's key and
	// the trust records. Nor the desktop app's browser profile on this machine, which holds
	// the owner's own key and sign-in: a key that may only read files would read itself into
	// an owner's.
	f := fence.New(opts.Home).Protect(opts.StateDir, opts.OpenURLDir).
		Protect(hostenv.DesktopDataDirs(opts.Home, os.Environ(), opts.Env())...)
	a.Metrics = &metrics.Service{}
	a.Metrics.Register(a.Router)
	go a.Metrics.Keep(ctx)
	if a.OpenURL != nil {
		// A spawned process's login-link token dies with it.
		links := a.OpenURL
		a.Processes.OnExit(func(p *process.Process) { links.RevokePID(p.PID) })
	}
	(&process.Service{Manager: a.Processes, Fence: f, Env: opts.Env, Links: a.OpenURL}).Register(a.Router)
	(&terminal.Service{Manager: a.Processes, Fence: f, Env: opts.Env, Links: a.OpenURL}).Register(a.Router)
	(&tmux.Service{Env: opts.Env}).Register(a.Router)
	(&files.Service{Fence: f}).Register(a.Router)
	a.git = &gitops.Service{Fence: f, Env: opts.Env}
	a.git.Register(a.Router)
	a.codex = &codex.Service{Fence: f, Env: opts.Env, Links: a.OpenURL}
	a.codex.Register(a.Router)
	claudeHome := filepath.Join(opts.Home, ".claude")
	if dir := hostenv.Get(opts.Env(), "CLAUDE_CONFIG_DIR"); dir != "" {
		claudeHome = dir
	}
	stateDir := ""
	if opts.StateDir != "" {
		stateDir = filepath.Join(opts.StateDir, "claude")
	}
	a.Sessions = registry.Open(stateDir, claudeHome)
	(&claude.Service{Manager: a.Processes, Registry: a.Sessions, Fence: f, Env: opts.Env, Links: a.OpenURL}).Register(a.Router)
	a.startSessions(ctx, opts, f)
	// A client can ask for a CLI to be updated, or the machine can do it by itself when idle;
	// host.info then reports the new version.
	a.Tools = &tools.Service{Env: opts.Env, Registry: os.Getenv("OUTPOST_TOOLS_REGISTRY"), AntigravityManifests: os.Getenv("OUTPOST_ANTIGRAVITY_MANIFESTS"), Refresh: func(tool, version string) {
		a.toolsMu.Lock()
		a.tools[tool] = version
		a.toolsMu.Unlock()
	}, Logf: log.Printf}
	if opts.StateDir != "" {
		a.Tools.StatePath = filepath.Join(opts.StateDir, "tools.json")
	}
	if a.Sessions2 != nil {
		a.Tools.Busy = a.Sessions2.HarnessBusy
	} else {
		// Without the session store nothing can say a CLI is idle.
		a.Tools.Busy = func(context.Context, string) (bool, error) {
			return true, fmt.Errorf("sessions are off")
		}
	}
	a.Tools.Register(a.Router)
	if opts.DetectTools {
		env := opts.Env()
		for _, c := range tools.CLIs {
			a.tools[c.Bin] = hostenv.Version(env, c.Bin)
		}
		a.tools["python"] = hostenv.Version(env, "python3")
	}
	return a
}

// startSessions opens the session store and serves the session contract. The record lives in
// the state directory; without one (tests) it goes in a temporary directory.
func (a *Agent) startSessions(ctx context.Context, opts Options, f fence.Fence) {
	dir := opts.StateDir
	if dir == "" {
		tmp, err := os.MkdirTemp("", "outpost-sessions-")
		if err != nil {
			log.Printf("sessions are off: %v", err)
			return
		}
		dir = tmp
		a.tempDir = tmp
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("sessions are off: %v", err)
		return
	}
	// A named CLI home must still resolve to the same directory when the
	// session process runs in the user's project.
	dir, err := filepath.Abs(dir)
	if err != nil {
		log.Printf("sessions are off: %v", err)
		return
	}
	// MkdirAll sets the mode only when it makes the directory. One made earlier, or by hand,
	// with wider permissions is narrowed: keys, trusted peers and session history live here.
	_ = os.Chmod(dir, 0o700)
	store, err := session.Open(filepath.Join(dir, "sessions.db"))
	if err != nil {
		log.Printf("sessions are off: %v", err)
		return
	}
	shapes := &shapeLog{path: filepath.Join(dir, "shapes.jsonl"), version: opts.Version}
	shapes.register(a.Router)
	debug := &wireDebug{captures: make(map[debugKey]*capture)}
	debug.register(a.Router)
	a.journal = &wireJournal{stateDir: dir}
	a.journal.watch(ctx, opts.WireLog)
	onWire := func(id, direction string, line []byte) {
		debug.record(id, direction, line)
		a.journal.record(id, direction, line)
	}
	googleAdapter := &antigravity.Adapter{Env: opts.Env, OnUnknown: shapes.record, OnWire: onWire}
	openCodeAdapter := &opencode.Adapter{Env: opts.Env, OnUnknown: shapes.record, OnWire: onWire}
	piAdapter := &pi.Adapter{Env: opts.Env, OnUnknown: shapes.record, OnWire: onWire}
	grokAdapter := &grok.Adapter{Env: opts.Env, OnUnknown: shapes.record, OnWire: onWire}
	claudeAdapter := &claudecode.Adapter{Env: opts.Env, Logf: log.Printf, OnUnknown: shapes.record, OnWire: onWire}
	codexAdapter := &codexcli.Adapter{Env: opts.Env, Version: opts.Version, Logf: log.Printf, OnUnknown: shapes.record, OnWire: onWire}
	if links := a.OpenURL; links != nil {
		// Each session process carries a token, so a URL it (or anything it starts) opens is
		// known to be that session's.
		spawn := func(sessionID string) ([]string, func(int), func()) {
			token := links.Mint(sessionHint + sessionID)
			var env []string
			for k, v := range openurl.TokenEnv(token) {
				if v != nil {
					env = append(env, k+"="+*v)
				}
			}
			return env, func(pid int) { links.Bind(token, pid) }, func() { links.Revoke(token) }
		}
		openCodeAdapter.Spawn, piAdapter.Spawn = spawn, spawn
		claudeAdapter.Spawn, codexAdapter.Spawn, googleAdapter.Spawn, grokAdapter.Spawn = spawn, spawn, spawn, spawn
	}
	svc := session.New(store)
	a.startCatalog(dir, svc, claudeAdapter, codexAdapter, googleAdapter, grokAdapter, openCodeAdapter, piAdapter)
	svc.Logf = log.Printf
	if links := a.OpenURL; links != nil {
		// A tool server's sign-in is returned to the details pane; allow its callback there.
		svc.AnnounceSignIn = func(u *url.URL) {
			host, port, path, callback := openurl.ParseRedirect(u)
			if callback {
				links.Announce(host, port, path)
			}
		}
	}
	if err := svc.EachAgentDocument(context.Background(), func(id, doc string) error {
		return restoreDocument(dir, id, doc)
	}); err != nil {
		log.Printf("named agents: restoring definitions: %v", err)
	}
	svc.HomeMachine = opts.DeviceID
	svc.MCPURL = opts.MCPURL
	svc.Folder = session.FolderCheck(&f)
	svc.Attachment = session.AttachmentCheck(&f)
	legacy := a.Sessions
	svc.MoreFolders = func() []session.FolderUse { return legacyFolders(legacy.List()) }
	registerDefinitions(a.Router, dir, opts.Home, svc, a)
	svc.Repository = a.git.Repository
	svc.Worktree = a.git.NewWorktree
	svc.Prepare = a.git.PrepareWorktree
	svc.DiscardPreparation = a.git.DiscardPreparation
	svc.PrepareGitHub = a.git.PrepareGitHub
	svc.GitHubFolder = a.git.GitHubFolder
	svc.DiscardGitHub = a.git.DiscardGitHub
	svc.RemoveWorktree = a.git.RemoveWorktree
	svc.PruneWorktrees = a.git.PruneWorktrees
	svc.IsOwnWorktree = a.git.IsOwnWorktree
	svc.Clones = a.git.GitHubClones
	svc.LocalMCP, svc.PublicMCP = opts.LocalMCP, opts.PublicMCP
	svc.AgentMigration = opts.AgentMigration
	svc.ScheduleMigrationSafe = func() error {
		binary, err := os.Executable()
		if err != nil {
			return err
		}
		prev := update.PrevPath(binary)
		if _, err := os.Stat(prev); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		supported, err := storeversion.Probe(context.Background(), prev)
		if err != nil || supported < 1 {
			return fmt.Errorf("install the compatibility host release before enabling named schedules; the fallback binary has no store guard")
		}
		return nil
	}
	if err := svc.Recover(context.Background()); err != nil {
		log.Printf("sessions: recovering after a restart: %v", err)
	}
	svc.Register(a.Router)
	a.Sessions2 = svc
}

// startCatalog serves models.list and usage.read. Limits a running Claude session reports go
// into what usage.read returns.
func (a *Agent) startCatalog(dir string, svc *session.Service, claudeAdapter *claudecode.Adapter, codexAdapter *codexcli.Adapter, googleAdapter *antigravity.Adapter, grokAdapter *grok.Adapter, openCodeAdapter *opencode.Adapter, piAdapter *pi.Adapter) {
	a.Catalog = catalog.New()
	a.Catalog.Logf = log.Printf
	a.profiles = make(map[string][]string)
	for _, harness := range []string{session.HarnessClaude, session.HarnessCodex} {
		names, err := profiles.List(dir, harness)
		if err != nil {
			log.Printf("listing %s subscription profiles: %v", harness, err)
		}
		a.profiles[harness] = names
		for _, name := range append([]string{""}, names...) {
			env := a.opts.Env
			if name != "" {
				ref := profiles.Ref{Harness: harness, Name: name}
				env = ref.Environment(dir, env)
			}
			observe := func(key string, limits []catalog.Limit) { a.Catalog.Observe(harness, name, key, limits) }
			switch harness {
			case session.HarnessClaude:
				adapter := *claudeAdapter
				adapter.Env = env
				provider := &claudecode.Catalog{Adapter: &adapter, OnLimits: observe}
				adapter.OnRateLimit = provider.RateLimitEvent
				a.Catalog.Add(name, provider)
				svc.AddProfile(name, &adapter)
			case session.HarnessCodex:
				adapter := *codexAdapter
				adapter.Env = env
				adapter.OnRateLimits = func(key string, raw json.RawMessage) { observe(key, codexcli.Limits(raw)) }
				a.Catalog.Add(name, &codexcli.Catalog{Adapter: &adapter})
				svc.AddProfile(name, &adapter)
			}
		}
	}
	svc.AddProfile("", googleAdapter)
	a.Catalog.Add("", googleAdapter)
	svc.AddProfile("", openCodeAdapter)
	a.Catalog.Add("", openCodeAdapter)
	svc.AddProfile("", piAdapter)
	a.Catalog.Add("", piAdapter)
	// A running Grok pushes its model list when it changes; the picker shows it at once.
	grokAdapter.OnModels = func(models []catalog.Model) { a.Catalog.SetModels(session.HarnessGrok, "", models) }
	svc.AddProfile("", grokAdapter)
	a.Catalog.Add("", grokAdapter)
	a.Catalog.Register(a.Router)
}

// GitHubCapability says session.start takes worktree.github: the machine clones a GitHub
// repository with the token the control plane keeps for the account.
const GitHubCapability = "session.github"

// SetGitHubToken gives the agent the way to ask the control plane for the account's GitHub
// token. Set before the first connection, so the first hello carries GitHubCapability.
func (a *Agent) SetGitHubToken(f func(ctx context.Context, repo string) (string, error)) {
	a.git.GitHubToken = f
}

// Capabilities lists what a client may send this agent over its channel: every routed method,
// the methods the channel answers itself (host.info, auth.token, grants.list, mcp.set), the
// stream.* notifications, and feature flags.
func (a *Agent) Capabilities() []string {
	methods := a.Router.Methods()
	if a.git.GitHubToken != nil && a.Sessions2 != nil {
		methods = append(methods, GitHubCapability)
	}
	if a.Sessions2 != nil {
		methods = append(methods, session.ReloadCapability, session.RemindCapability, session.PauseScheduleCapability, session.CompactAfterCapability, "agents.multiSchedules", "agents.scheduleHistory", "agents.weeklySchedule", "agents.cwd", "agents.profileSettings")
	}
	return append([]string{wire.MethodHostInfo, wire.MethodAuthToken, wire.MethodGrantsList, wire.MethodMcpSet, wire.MethodMachinesSet,
		wire.MethodStreamData, wire.MethodStreamEof, wire.MethodStreamError, wire.MethodStreamAck,
		metrics.Capability, session.InspectIfRunningCapability, session.SubagentControlCapability, session.SubagentRouteCapability, session.LifecycleClearedCapability, session.QuestionsCapability, session.QuestionAnswerCapability, session.QuestionSnoozeCapability, session.QuestionDelegateCapability}, methods...)
}

// probeMissing looks again, in the background, for an agent CLI that was not there when the
// agent started, so one installed since shows up in a later hello without a restart. It never
// blocks hello (a stalled `--version` would stall host.info), runs one probe at a time and at
// most every probeEvery.
func (a *Agent) probeMissing() {
	if !a.opts.DetectTools {
		return
	}
	a.toolsMu.Lock()
	missing := slices.ContainsFunc(tools.CLIs, func(c tools.CLI) bool { return a.tools[c.Bin] == "" })
	due := missing && !a.probing && time.Since(a.probedAt) >= probeEvery
	refresh := false
	if due {
		a.probing, a.probedAt = true, time.Now()
		if a.opts.RefreshEnv != nil && time.Since(a.refreshedAt) >= refreshEvery {
			refresh, a.refreshedAt = true, time.Now()
		}
	}
	a.toolsMu.Unlock()
	if !due {
		return
	}
	go func() {
		defer func() {
			a.toolsMu.Lock()
			a.probing = false
			a.toolsMu.Unlock()
		}()
		if refresh {
			a.opts.RefreshEnv()
		}
		env := a.opts.Env()
		for _, c := range tools.CLIs {
			tool := c.Bin
			a.toolsMu.Lock()
			have := a.tools[tool] != ""
			a.toolsMu.Unlock()
			if have || hostenv.LookPath(env, tool) == "" {
				continue
			}
			if v := hostenv.Version(env, tool); v != "" {
				a.toolsMu.Lock()
				if a.tools[tool] == "" {
					a.tools[tool] = v
				}
				a.toolsMu.Unlock()
			}
		}
	}()
}

// allModes is the permission modes of a CLI that has them all, in the order clients list them.
// Each hello gets its own copy.
var allModes = []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}

// harnessModes is the permission modes this machine offers for a harness, most permissive first,
// as host.hello lists them. A harness without a list of its own offers them all, as clients take it.
func (a *Agent) harnessModes(harness string) []wire.SessionMode {
	h := a.Hello()
	var t *wire.ToolVersion
	switch harness {
	case "antigravity":
		t = h.Antigravity
	case "opencode":
		t = h.Opencode
	case "pi":
		t = h.Pi
	case "grok":
		t = h.Grok
	}
	if t != nil && len(t.PermissionModes) > 0 {
		return t.PermissionModes
	}
	return slices.Clone(allModes)
}

// Hello builds host.hello.
func (a *Agent) Hello() wire.HostHelloParams {
	a.probeMissing()
	h := wire.HostHelloParams{
		DeviceID: a.opts.DeviceID, InstanceID: a.instanceID, StartedAt: a.startedAt.Format(time.RFC3339Nano),
		Hostname: a.facts.Hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, User: a.facts.User, Home: a.opts.Home,
		AgentVersion: a.opts.Version, Protocol: wire.Protocol, Capabilities: a.Capabilities(),
	}
	a.toolsMu.Lock()
	defer a.toolsMu.Unlock()
	if v := a.tools["codex"]; v != "" {
		h.Codex = &wire.ToolVersion{Version: v, Profiles: a.profiles["codex"]}
	}
	if v := a.tools["claude"]; v != "" {
		h.Claude = &wire.ToolVersion{Version: v, Profiles: a.profiles["claude"]}
	}
	if v := a.tools["agy"]; v != "" {
		h.Antigravity = &wire.ToolVersion{Version: v}
		if antigravity.SupportsACP(v) {
			modes := []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAcceptEdits, wire.SessionModeAsk}
			if antigravity.SupportsAuto(v) {
				modes = slices.Clone(allModes)
			}
			h.Antigravity.PermissionModes = modes
		}
	}
	if v := a.tools["opencode"]; v != "" {
		h.Opencode = &wire.ToolVersion{Version: v}
		if opencode.SupportsACP(v) {
			h.Opencode.PermissionModes = slices.Clone(allModes)
		}
	}
	if v := a.tools["pi"]; v != "" {
		h.Pi = &wire.ToolVersion{Version: v}
		if pi.SupportsRPC(v) {
			h.Pi.PermissionModes = slices.Clone(allModes)
		}
	}
	if v := a.tools["grok"]; v != "" {
		// An older CLI is listed, so that it can be updated from here, with no modes: nothing
		// can be started on it.
		h.Grok = &wire.ToolVersion{Version: v}
		if grok.SupportsACP(v) {
			h.Grok.PermissionModes = slices.Clone(allModes)
		}
	}
	if v := a.tools["python"]; v != "" {
		h.Python = &wire.ToolVersion{Version: v}
	}
	return h
}

// SafeHello is the host.hello the control plane gets: enough to route and to show a version,
// and nothing that names the machine or its user. A paired client reads the full Hello from
// host.info, inside its encrypted channel.
func (a *Agent) SafeHello() wire.HostHelloParams {
	return wire.HostHelloParams{
		DeviceID: a.opts.DeviceID, InstanceID: a.instanceID, StartedAt: a.startedAt.Format(time.RFC3339Nano),
		OS: runtime.GOOS, Arch: runtime.GOARCH, AgentVersion: a.opts.Version, Protocol: wire.Protocol,
	}
}

// SetNotifier gives the login-link service where to send host.openUrl for a link no session
// claims: in the agent, notify reaches the owner's browsers that hold steer.
func (a *Agent) SetNotifier(notify func(method string, params any) error) {
	if a.OpenURL == nil {
		return
	}
	a.OpenURL.Notify = func(method string, params any) error {
		// A link opened by a session's own CLI is part of that session: it is kept in its
		// conversation, where every device sees it and it survives a reload. It goes nowhere
		// else, and never to the server.
		if p, ok := params.(wire.HostOpenURLParams); ok && method == wire.MethodHostOpenUrl && a.Sessions2 != nil &&
			p.SessionHint != nil && strings.HasPrefix(*p.SessionHint, sessionHint) {
			link := map[string]any{"id": p.ID, "url": p.URL, "source": p.Source}
			if p.RedirectPort != nil {
				link["redirectPort"], link["redirectHost"], link["redirectPath"] = *p.RedirectPort, wire.Val(p.RedirectHost, "localhost"), wire.Val(p.RedirectPath, "")
			}
			return a.Sessions2.AddItem(context.Background(), strings.TrimPrefix(*p.SessionHint, sessionHint), "link", link)
		}
		return notify(method, params)
	}
}

// sessionHint marks a login-link spawn as belonging to a session of the session service.
const sessionHint = "session:"

// Shutdown ends the agent's processes (TERM, then KILL after grace).
func (a *Agent) Shutdown(grace time.Duration) {
	a.stop()
	if a.OpenURL != nil {
		a.OpenURL.Close()
	}
	a.codex.Close()
	if a.Sessions2 != nil {
		_ = a.Sessions2.Close()
	}
	if a.journal != nil {
		a.journal.close()
	}
	if a.tempDir != "" {
		_ = os.RemoveAll(a.tempDir)
	}
	a.Processes.Shutdown(grace)
}
