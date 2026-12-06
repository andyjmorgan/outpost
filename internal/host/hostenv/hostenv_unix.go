//go:build unix

package hostenv

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// SameName reports whether two environment variable names are the same one: case matters on Unix.
func SameName(a, b string) bool { return a == b }

// HomeOf is the home directory env names ($HOME).
func HomeOf(env []string) string { return Get(env, "HOME") }

// IsPath reports whether name is a path (it has a slash) rather than a command to look up.
func IsPath(name string) bool { return strings.Contains(name, "/") }

// executable is candidate when it is a file someone may run.
func executable(_ []string, candidate string) string {
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		return candidate
	}
	return ""
}

// installed finds nothing on Unix: a tool is on PATH or it is not there.
func installed(string) string { return "" }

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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-l", "-c", "env -0")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil
	}
	var env []string
	for _, kv := range strings.Split(out.String(), "\x00") {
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
