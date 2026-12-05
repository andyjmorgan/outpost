//go:build windows

package hostenv

import (
	"os"
	"path/filepath"
	"strings"
)

// SameName reports whether two environment variable names are the same one: Windows ignores
// case (Path is PATH).
func SameName(a, b string) bool { return strings.EqualFold(a, b) }

// HomeOf is the home directory env names: %HOME% when something (Git for Windows, say) set it,
// else %USERPROFILE%, which is what Windows itself uses.
func HomeOf(env []string) string {
	if h := Get(env, "HOME"); h != "" {
		return h
	}
	return Get(env, "USERPROFILE")
}

// IsPath reports whether name is a path (it has a slash, a backslash or a drive) rather than a
// command to look up.
func IsPath(name string) bool {
	return strings.ContainsAny(name, `/\`) || filepath.VolumeName(name) != ""
}

// executable is candidate, or candidate with one of PATHEXT's extensions, when that is a file.
// Windows has no execute bit: the extension decides what runs.
func executable(env []string, candidate string) string {
	exts := filepath.SplitList(strings.ToLower(Get(env, "PATHEXT")))
	if len(exts) == 0 {
		exts = []string{".com", ".exe", ".bat", ".cmd"}
	}
	isFile := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	ext := strings.ToLower(filepath.Ext(candidate))
	for _, e := range exts {
		if e != "" && ext == e {
			if isFile(candidate) {
				return candidate
			}
			return ""
		}
	}
	for _, e := range exts {
		if e != "" && isFile(candidate+e) {
			return candidate + e
		}
	}
	return ""
}

// loginShellEnv is nothing on Windows: there is no login shell to ask, and the agent, started by
// the Task Scheduler at logon, already has the user's environment as Explorer gives it.
func loginShellEnv() []string { return nil }

// withLocalBin puts %USERPROFILE%\.local\bin on PATH, where Claude Code's native installer puts
// claude.exe.
func withLocalBin(env []string) []string {
	home := Get(env, "USERPROFILE")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	path := Get(env, "PATH")
	dir := filepath.Join(home, ".local", "bin")
	for _, d := range filepath.SplitList(path) {
		if strings.EqualFold(filepath.Clean(d), dir) {
			return env
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return env
	}
	if path == "" {
		path = dir
	} else {
		path += string(filepath.ListSeparator) + dir
	}
	return Merge(env, map[string]*string{"PATH": &path})
}
