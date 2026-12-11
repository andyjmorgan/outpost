//go:build !linux

package pi

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"
)

// piProcesses asks ps for the processes named pi and lsof for their working folders, where both
// are installed (macOS has them). Elsewhere, and on Windows, none are seen: only a file written
// in the last few seconds is taken as open.
func piProcesses() []piProcess {
	if goruntime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ps, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var pids []string
	sc := bufio.NewScanner(bytes.NewReader(ps))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid == self || !isPi([]byte(strings.Join(fields[1:], "\x00"))) {
			continue
		}
		pids = append(pids, fields[0])
	}
	if len(pids) == 0 {
		return nil
	}
	out, _ := exec.CommandContext(ctx, "lsof", "-a", "-d", "cwd", "-Fn", "-p", strings.Join(pids, ",")).Output()
	var procs []piProcess
	pid := 0
	for line := range strings.SplitSeq(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid > 0:
			procs = append(procs, piProcess{pid: pid, cwd: line[1:]})
		}
	}
	return procs
}
