//go:build !linux

package liveness

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// Elsewhere lsof answers both questions where it is installed (macOS has it). Without it,
// nothing can be told.
func locked(path string) (bool, error) { return lsof(path, true) }
func open(path string) (bool, error)   { return lsof(path, false) }

func lsof(path string, lockOnly bool) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if runtime.GOOS == "windows" {
		return false, ErrUnsupported
	}
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return false, ErrUnsupported
	}
	out, err := exec.Command(bin, "-F", "pfl", "--", path).Output()
	if err != nil {
		// lsof exits 1 when nothing has the file open.
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(out) == 0 {
			return false, nil
		}
		return false, err
	}
	self := "p" + strconv.Itoa(os.Getpid())
	pid := ""
	for line := range strings.SplitSeq(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid = line
		case pid == self || pid == "":
		case !lockOnly && strings.HasPrefix(line, "f"):
			return true, nil
		case lockOnly && strings.HasPrefix(line, "l") && line != "l" && line != "l ":
			return true, nil
		}
	}
	return false, nil
}
