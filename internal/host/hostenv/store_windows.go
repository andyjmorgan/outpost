//go:build windows

package hostenv

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// storeTool is a command line tool that a Microsoft Store app carries inside its package.
type storeTool struct {
	// pkg matches the package's full name, OpenAI.Codex_26.1201.5006.0_x64__2p2nqsd0c76g0, and
	// captures its version.
	pkg *regexp.Regexp
	// file is the tool, under the package's folder.
	file string
}

// storeTools are the tools looked for in a Store app when they are not on PATH. The Codex desktop
// app has the codex CLI in it and puts no `codex` command on PATH.
var storeTools = map[string]storeTool{
	"codex": {regexp.MustCompile(`(?i)^OpenAI\.Codex_(\d+(?:\.\d+)*)_`), `app\resources\codex.exe`},
}

// packagesKey lists the Store packages installed for this user, each with its folder. The folder
// they are all in (Program Files\WindowsApps) cannot be listed without elevation, though a
// program in it can be run by its full path: so the names come from here.
const packagesKey = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

// installed finds a tool that is not on PATH in the Store app that carries it ("" when there is
// none). The folder's name has the app's version in it and changes with every update, so it is
// looked up each time.
func installed(_ []string, name string) string {
	tool, ok := storeTools[strings.TrimSuffix(strings.ToLower(name), ".exe")]
	if !ok {
		return ""
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, packagesKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return ""
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return ""
	}
	for _, pkg := range newestFirst(names, tool.pkg) {
		k, err := registry.OpenKey(registry.CURRENT_USER, packagesKey+`\`+pkg, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		root, _, err := k.GetStringValue("PackageRootFolder")
		k.Close()
		if err != nil || root == "" {
			continue
		}
		path := filepath.Join(root, tool.file)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path
		}
	}
	return ""
}

// newestFirst is the names that re matches, by the version it captures, newest first.
func newestFirst(names []string, re *regexp.Regexp) []string {
	type found struct {
		name    string
		version []int
	}
	var all []found
	for _, name := range names {
		m := re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		f := found{name: name}
		for _, part := range strings.Split(m[1], ".") {
			n, _ := strconv.Atoi(part)
			f.version = append(f.version, n)
		}
		all = append(all, f)
	}
	newer := func(a, b []int) bool {
		for i := 0; i < len(a) && i < len(b); i++ {
			if a[i] != b[i] {
				return a[i] > b[i]
			}
		}
		return len(a) > len(b)
	}
	// A handful at most: insertion sort.
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && newer(all[j].version, all[j-1].version); j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.name
	}
	return out
}
