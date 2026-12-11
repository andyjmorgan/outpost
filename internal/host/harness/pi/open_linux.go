package pi

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// piProcesses reads /proc. Pi's process name is "pi" once it has started; before that it is
// node running Pi's script. Processes this user cannot read are not seen; Pi runs as the same
// user as the host.
func piProcesses() []piProcess {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []piProcess
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || !isPi(cmdline) {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(dir, "cwd"))
		if err != nil {
			continue
		}
		environ, _ := os.ReadFile(filepath.Join(dir, "environ"))
		outpost := bytes.HasPrefix(environ, []byte("OUTPOST_PI_MCP=")) || bytes.Contains(environ, []byte("\x00OUTPOST_PI_MCP="))
		out = append(out, piProcess{pid: pid, cwd: cwd, outpost: outpost})
	}
	return out
}
