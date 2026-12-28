// Package tools keeps the coding CLIs on a machine up to date: it runs each one's own updater
// when a client asks, or by itself when the machine is set to (auto.go), and reports the version
// before and after.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Claude, Codex, OpenCode and Pi publish their latest versions to npm.
var packages = map[string]string{
	"claude":   "@anthropic-ai/claude-code",
	"codex":    "@openai/codex",
	"opencode": "opencode-ai",
	"pi":       "@earendil-works/pi-coding-agent",
}

// DefaultRegistry is the npm registry.
const DefaultRegistry = "https://registry.npmjs.org"

// The platform manifests used by Google's official Antigravity CLI installer.
const antigravityManifests = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests"

// CLI is one agent CLI: the harness it serves, which names it to clients, and its executable.
type CLI struct{ Harness, Bin string }

// CLIs is every agent CLI, in the order they are listed. A new harness is one line here.
var CLIs = []CLI{
	{"claude", "claude"},
	{"codex", "codex"},
	{"antigravity", "agy"},
	{"grok", "grok"},
	{"opencode", "opencode"},
	{"pi", "pi"},
}

// Each CLI updates itself with its own "update"; this only knows which command to run.
var updaters = func() map[string][]string {
	out := make(map[string][]string, len(CLIs))
	for _, c := range CLIs {
		out[c.Harness] = []string{c.Bin, "update"}
	}
	out["opencode"] = []string{"opencode", "upgrade"}
	return out
}()

// Service runs updates, one at a time per tool.
type Service struct {
	// Env is the environment the CLIs run in (the user's login environment).
	Env func() []string
	// Refresh receives the executable name and its new version for host.info.
	Refresh func(tool, version string)
	// Timeout bounds one update (default 5 minutes).
	Timeout time.Duration
	// Registry is where latest versions are read (default the npm registry).
	Registry string
	// AntigravityManifests overrides the Google platform manifest base.
	AntigravityManifests string
	// HTTP is the client for that (default a short-timeout one).
	HTTP *http.Client

	// StatePath is tools.json, where the Update CLIs when idle setting and what it has seen
	// are kept (empty: in memory only).
	StatePath string
	// Allowed reports the account's cli_auto_update switch (nil: off).
	Allowed func() bool
	// Busy reports whether a session of the harness is working: in a turn, waiting on the
	// person or running a background task (nil: never).
	Busy func(ctx context.Context, harness string) (bool, error)
	// Logf logs automatic updates (nil: not logged).
	Logf func(format string, args ...any)
	// Now is the clock (nil: time.Now).
	Now func() time.Time

	mu      sync.Mutex
	running map[string]bool
	latest  map[string]seen

	autoMu sync.Mutex
	auto   *autoState
	held   map[string]string // the target each tool was last held back from, so it is logged once
}

type seen struct {
	version string
	at      time.Time
}

// Status is one CLI's version and whether a newer one is out.
type Status struct {
	Tool    string `json:"tool"`
	Current string `json:"current"`
	// Latest is empty when it could not be found out (the machine is offline).
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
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
	r.Handle(wire.MethodToolsCheck, func(c *rpc.Call) (any, error) {
		auto := s.AutoUpdate()
		return wire.ToolsCheckResult{Tools: wire.Each(s.Check(c.Ctx), s.statusWire), AutoUpdate: &auto}, nil
	}, false)
	s.registerAuto(r)
	r.Handle(wire.MethodToolsUpdate, rpc.Typed(func(c *rpc.Call, p *wire.ToolsUpdateParams) (any, error) {
		res, err := s.Update(c.Ctx, p.Tool)
		if err != nil {
			return nil, err
		}
		return wire.ToolsUpdateResult{Tool: res.Tool, Before: res.Before, After: res.After, Changed: res.Changed, Output: res.Output}, nil
	}), false)
}

func (st Status) wire() wire.ToolStatus {
	return wire.ToolStatus{Tool: st.Tool, Current: st.Current, Latest: wire.Opt(st.Latest), Available: st.Available}
}

// statusWire is a CLI's status for tools.check, with what automatic updating knows of it.
func (s *Service) statusWire(st Status) wire.ToolStatus {
	out := st.wire()
	out.LastAuto = s.lastAuto(st.Tool).wire()
	if st.Available {
		out.LatestSince = wire.Ptr(wire.Time(s.seeLatest(st.Tool, st.Latest)))
	}
	return out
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
	procgroup.CancelWith(cmd, procgroup.Stop)
	var combined bytes.Buffer
	cmd.Stdout, cmd.Stderr = &combined, &combined
	err := procgroup.Run(cmd)
	out := combined.Bytes()
	if len(out) > 8192 {
		out = out[len(out)-8192:]
	}
	res.Output = string(out)
	res.After = hostenv.Version(env, argv[0])
	res.Changed = res.After != "" && res.After != res.Before
	s.mu.Lock()
	delete(s.latest, tool) // what was newest is worth asking again
	s.mu.Unlock()
	if s.Refresh != nil && res.After != "" {
		s.Refresh(argv[0], res.After)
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

const latestFor = 30 * time.Minute

// Check probes the CLIs independently so one slow publisher cannot consume the others' time.
func (s *Service) Check(ctx context.Context) []Status {
	env := s.Env()
	statuses := make([]Status, len(CLIs))
	var probes sync.WaitGroup
	for i, c := range CLIs {
		probes.Go(func() {
			if current := hostenv.Version(env, c.Bin); current != "" {
				latest := s.latestVersion(ctx, env, c.Harness)
				statuses[i] = Status{Tool: c.Harness, Current: current, Latest: latest, Available: latest != "" && newer(latest, current)}
			}
		})
	}
	probes.Wait()
	out := []Status{}
	for _, st := range statuses {
		if st.Current != "" {
			out = append(out, st)
		}
	}
	return out
}

func (s *Service) versionURL(tool string) string {
	if tool == "antigravity" {
		base := s.AntigravityManifests
		if base == "" {
			base = antigravityManifests
		}
		platform := runtime.GOOS + "_" + runtime.GOARCH
		if runtime.GOOS == "linux" {
			// The Google installer selects the musl distribution on Alpine.
			for _, libc := range []string{"/lib/libc.musl-x86_64.so.1", "/lib/libc.musl-aarch64.so.1"} {
				if _, err := os.Stat(libc); err == nil {
					platform += "_musl"
					break
				}
			}
		}
		return strings.TrimRight(base, "/") + "/" + platform + ".json"
	}
	base := s.Registry
	if base == "" {
		base = DefaultRegistry
	}
	return strings.TrimRight(base, "/") + "/" + packages[tool] + "/latest"
}

func (s *Service) latestVersion(ctx context.Context, env []string, tool string) string {
	s.mu.Lock()
	if hit, ok := s.latest[tool]; ok && time.Since(hit.at) < latestFor {
		s.mu.Unlock()
		return hit.version
	}
	s.mu.Unlock()
	version := s.fetchLatest(ctx, env, tool)
	if version != "" {
		s.mu.Lock()
		if s.latest == nil {
			s.latest = map[string]seen{}
		}
		s.latest[tool] = seen{version: version, at: time.Now()}
		s.mu.Unlock()
	}
	return version
}

// fetchLatest asks for a tool's newest version: the Grok CLI itself, the others' publishers over
// HTTP. It is empty when that could not be found out.
func (s *Service) fetchLatest(ctx context.Context, env []string, tool string) string {
	if tool == "grok" {
		return grokLatest(ctx, env)
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.versionURL(tool), nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		Version string `json:"version"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil || body.Version == "" {
		return ""
	}
	return body.Version
}

// grokLatest asks the Grok CLI what the newest version on its channel is. xAI publishes that
// nowhere this could read it; the CLI's own check is the source.
func grokLatest(ctx context.Context, env []string) string {
	path := hostenv.LookPath(env, "grok")
	if path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "update", "--check", "--json")
	cmd.Env = env
	out, err := cmd.Output()
	var body struct {
		Latest string `json:"latestVersion"`
	}
	if err != nil || json.Unmarshal(out, &body) != nil {
		return ""
	}
	return body.Latest
}

// newer reports whether version a is later than b, comparing their dotted numbers.
func newer(a, b string) bool {
	pa, pb := numbers(a), numbers(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func numbers(v string) []int {
	var out []int
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r < '0' || r > '9' }) {
		n, err := strconv.Atoi(part)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}
