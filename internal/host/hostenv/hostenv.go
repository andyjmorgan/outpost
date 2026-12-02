// Package hostenv knows the machine the agent runs on: the user's login environment (what a
// terminal would have, not the service manager's bare one), the host facts paired clients read in
// host.info, and
// the versions of the agent CLIs installed.
package hostenv

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Merge applies overrides to base (a nil value removes the name) and returns a new environment.
func Merge(base []string, overrides map[string]*string) []string {
	if len(overrides) == 0 {
		return append([]string(nil), base...)
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if _, over := overrides[name]; over {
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
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v
		}
	}
	return ""
}

// Login captures the user's login-shell environment once (`$SHELL -l -c 'env -0'`, 10 s
// timeout) over the agent's own, and puts ~/.local/bin on PATH. Under systemd or launchd the
// agent's environment is bare; children should see what the user's terminal sees. On failure
// the agent's environment is used.
type Login struct {
	Disabled bool
	once     sync.Once
	env      []string
}

// Env returns the captured environment (a copy).
func (l *Login) Env() []string {
	l.once.Do(func() { l.env = l.capture() })
	return append([]string(nil), l.env...)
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

// Volatile names a login shell sets for itself that a child must not inherit from it.
var volatile = map[string]bool{"_": true, "PWD": true, "OLDPWD": true, "SHLVL": true, "PS1": true}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func loginShellEnv() []string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		if u, err := user.Current(); err == nil {
			shell = shellOf(u.Username)
		}
	}
	if shell == "" {
		return nil
	}
	// Interactive first: Debian's ~/.bashrc stops early for a non-interactive shell, and that is
	// where nvm, npm prefixes and many installers put PATH, so a plain login shell misses codex.
	// A profile that hangs or fails interactively still gets the plain login shell.
	// A shell that exits without running env (a .bashrc that execs another shell, which reads
	// EOF) gives no PATH: that is a failure too.
	if out, ok := runShell(shell, "-i", "-l", "-c", "env -0"); ok {
		if env := parseEnv(out); Get(env, "PATH") != "" {
			return env
		}
	}
	if out, ok := runShell(shell, "-l", "-c", "env -0"); ok {
		return parseEnv(out)
	}
	return nil
}

// runShell runs shell with args in a new session, so an interactive shell has no terminal to take
// over, and returns what it printed. On timeout the whole session goes, not just the shell, and a
// child still holding stdout open cannot hold the wait past WaitDelay.
func runShell(shell string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	// ErrWaitDelay: the shell itself succeeded, but something it started in the background still
	// holds stdout. What the shell printed is complete.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", false
	}
	return out.String(), true
}

func parseEnv(out string) []string {
	var env []string
	for _, kv := range strings.Split(out, "\x00") {
		// A profile that prints something leaves it in front of the first variable.
		if i := strings.LastIndexByte(kv[:max(0, strings.IndexByte(kv, '='))], '\n'); i >= 0 {
			kv = kv[i+1:]
		}
		name, _, ok := strings.Cut(kv, "=")
		if ok && envName.MatchString(name) && !volatile[name] {
			env = append(env, kv)
		}
	}
	return env
}

func shellOf(username string) string {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) >= 7 && fields[0] == username {
			return fields[6]
		}
	}
	return ""
}

func mergeLists(base, over []string) []string {
	overrides := map[string]*string{}
	for _, kv := range over {
		name, value, _ := strings.Cut(kv, "=")
		overrides[name] = &value
	}
	return Merge(base, overrides)
}

func withLocalBin(env []string) []string {
	home := Get(env, "HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	path := Get(env, "PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if !strings.Contains(":"+path+":", ":"+dir+":") {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				path = path + ":" + dir
			}
		}
	}
	return Merge(env, map[string]*string{"PATH": &path})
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
func Version(env []string, name string, args ...string) string {
	if len(args) == 0 {
		args = []string{"--version"}
	}
	path := LookPath(env, name)
	if path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return versionRE.FindString(string(out))
}

// LookPath finds name on env's PATH ("" when missing).
func LookPath(env []string, name string) string {
	for _, dir := range strings.Split(Get(env, "PATH"), ":") {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, name)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}
