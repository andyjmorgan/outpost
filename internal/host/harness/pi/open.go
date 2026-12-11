package pi

import (
	"path/filepath"
	"strings"
	"sync"
)

// Whether a conversation is open in another Pi. Pi takes no lock and keeps no file open: it
// appends a line at a time to the session file. A running Pi renames its process "pi", which
// also hides its arguments, so which conversation it has cannot be told, only its working
// folder. Every conversation of a folder where a Pi that Outpost did not start is running is
// taken as open, and so is a file written in the last few seconds. Not seen: a Pi that opened a
// conversation of another folder (with /resume or a path), which keeps its own folder.

// own are the processes this host started: Outpost's sessions are not open elsewhere.
var own = struct {
	sync.Mutex
	pids map[int]bool
}{pids: map[int]bool{}}

func ownStarted(pid int) {
	own.Lock()
	own.pids[pid] = true
	own.Unlock()
}

func ownGone(pid int) {
	own.Lock()
	delete(own.pids, pid)
	own.Unlock()
}

func isOwn(pid int) bool {
	own.Lock()
	defer own.Unlock()
	return own.pids[pid]
}

// piProcess is a running Pi: its process id and working folder.
type piProcess struct {
	pid int
	cwd string
	// outpost: started by an Outpost host (this one or another), which sets OUTPOST_PI_MCP.
	outpost bool
}

// openFolders are the working folders of the Pi processes Outpost did not start, by folderKey.
func openFolders() map[string]bool {
	out := map[string]bool{}
	for _, p := range piProcesses() {
		if p.outpost || isOwn(p.pid) || p.cwd == "" {
			continue
		}
		out[folderKey(p.cwd)] = true
	}
	return out
}

// folderKey is a folder as a process's working folder names it: links resolved.
func folderKey(dir string) string {
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

// isPi: the process is named pi (pi-rpc from Pi's RPC entry point), or is node (or another runtime) running a script named pi or
// Pi's package. cmdline is its arguments separated by NULs.
func isPi(cmdline []byte) bool {
	args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	base := func(p string) string { return strings.TrimSpace(p[strings.LastIndexAny(p, `/\`)+1:]) }
	run := base(args[0])
	if run == "pi" || run == "pi-rpc" {
		return true
	}
	script := strings.HasPrefix(run, "node") || strings.HasPrefix(run, "bun") || strings.HasPrefix(run, "python")
	return script && len(args) > 1 && (base(args[1]) == "pi" || strings.Contains(args[1], "pi-coding-agent"))
}
