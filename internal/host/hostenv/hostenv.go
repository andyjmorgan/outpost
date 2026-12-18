// Package hostenv knows the machine the agent runs on: the user's login environment (what a
// terminal would have, not the service manager's bare one), the host facts paired clients read in
// host.info, and
// the versions of the agent CLIs installed.
package hostenv

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Merge applies overrides to base (a nil value removes the name) and returns a new environment.
func Merge(base []string, overrides map[string]*string) []string {
	if len(overrides) == 0 {
		return append([]string(nil), base...)
	}
	out := make([]string, 0, len(base)+len(overrides))
	overridden := func(name string) bool {
		if _, ok := overrides[name]; ok {
			return true
		}
		for o := range overrides {
			if SameName(o, name) { // Windows: Path is PATH
				return true
			}
		}
		return false
	}
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if overridden(name) {
			continue
		}
		out = append(out, kv)
	}
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if v := overrides[name]; v != nil && name != "" && !strings.ContainsAny(name, "=\x00") {
			out = append(out, name+"="+*v)
		}
	}
	return out
}

// Get returns name's value in env.
func Get(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if n, v, ok := strings.Cut(env[i], "="); ok && SameName(n, name) {
			return v
		}
	}
	return ""
}

// Login captures the user's login-shell environment once (`$SHELL -l -c 'env -0'`, 10 s
// timeout) over the agent's own, and puts ~/.local/bin on PATH. Under systemd or launchd the
// agent's environment is bare; children should see what the user's terminal sees. On failure
// the agent's environment is used. Windows has no login shell to ask: there the agent's own
// environment is the user's already, and %USERPROFILE%\.local\bin is added to PATH.
type Login struct {
	Disabled bool
	once     sync.Once
	mu       sync.Mutex
	env      []string
}

// Env returns the captured environment (a copy).
func (l *Login) Env() []string {
	l.once.Do(func() { l.env = l.capture() })
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.env...)
}

// Refresh captures the login environment again, so a PATH change made since start-up (an
// installer adding its directory in ~/.bashrc) reaches what is looked up and started from now on.
// A failed capture keeps the environment there is.
func (l *Login) Refresh() {
	l.Env()
	if l.Disabled {
		return
	}
	captured := loginShellEnv()
	if len(captured) == 0 {
		return
	}
	env := withLocalBin(mergeLists(os.Environ(), captured))
	l.mu.Lock()
	l.env = env
	l.mu.Unlock()
}

func (l *Login) capture() []string {
	base := os.Environ()
	if !l.Disabled {
		if captured := loginShellEnv(); len(captured) > 0 {
			base = mergeLists(base, captured)
		}
	}
	return withLocalBin(base)
}

func mergeLists(base, over []string) []string {
	overrides := map[string]*string{}
	for _, kv := range over {
		name, value, _ := strings.Cut(kv, "=")
		overrides[name] = &value
	}
	return Merge(base, overrides)
}

// Facts are the host's identity, for host.info (never sent to the control plane).
type Facts struct {
	Hostname, User, Home string
}

// Host returns the hostname, user name and home directory.
func Host() Facts {
	f := Facts{}
	f.Hostname, _ = os.Hostname()
	if u, err := user.Current(); err == nil {
		f.User, f.Home = u.Username, u.HomeDir
	}
	if f.Home == "" {
		f.Home, _ = os.UserHomeDir()
	}
	if f.User == "" {
		f.User = os.Getenv("USER")
	}
	return f
}

var versionRE = regexp.MustCompile(`\d+\.\d+(\.\d+)?([-+.][0-9A-Za-z.-]+)?`)

// Version runs `<name> --version` (or `python3 --version`) with env's PATH and returns the
// version it prints, "" when the tool is missing or says nothing usable.
func Version(env []string, name string) string {
	path := LookPath(env, name)
	if path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return versionRE.FindString(string(out))
}

// LookPath finds name on env's PATH ("" when missing). On Windows a name without an extension
// is tried with each of PATHEXT's (.exe, .cmd and the rest), as the shell would, and a tool that
// only a Store app carries (codex, in the Codex desktop app) is found there when PATH has none.
func LookPath(env []string, name string) string {
	for _, dir := range filepath.SplitList(Get(env, "PATH")) {
		if dir == "" {
			continue
		}
		if found := executable(env, filepath.Join(dir, name)); found != "" {
			return found
		}
	}
	return installed(name)
}
