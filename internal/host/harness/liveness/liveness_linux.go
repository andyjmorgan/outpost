package liveness

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// locked reads /proc/locks, where each line ends in MAJOR:MINOR:INODE of a locked file.
func locked(path string) (bool, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false, ErrUnsupported
	}
	f, err := os.Open("/proc/locks")
	if err != nil {
		return false, ErrUnsupported
	}
	defer f.Close()
	suffix := ":" + strconv.FormatUint(st.Ino, 10)
	dev := fmt.Sprintf("%02x:%02x", major(uint64(st.Dev)), minor(uint64(st.Dev)))
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		for _, field := range fields {
			if !strings.HasSuffix(field, suffix) {
				continue
			}
			// MAJOR:MINOR:INODE, in hex for the device.
			parts := strings.Split(field, ":")
			if len(parts) == 3 && sameDev(parts[0]+":"+parts[1], dev) {
				return true, nil
			}
		}
	}
	return false, sc.Err()
}

func sameDev(a, b string) bool {
	pa, pb := strings.Split(a, ":"), strings.Split(b, ":")
	if len(pa) != 2 || len(pb) != 2 {
		return false
	}
	for i := range 2 {
		x, err1 := strconv.ParseUint(pa[i], 16, 32)
		y, err2 := strconv.ParseUint(pb[i], 16, 32)
		if err1 != nil || err2 != nil || x != y {
			return false
		}
	}
	return true
}

func major(dev uint64) uint64 { return ((dev >> 8) & 0xfff) | ((dev >> 32) &^ 0xfff) }
func minor(dev uint64) uint64 { return (dev & 0xff) | ((dev >> 12) &^ 0xff) }

// open looks through every process's open files (/proc/<pid>/fd) for path. Processes this user
// cannot read are not seen; a harness runs as the same user as the host.
func open(path string) (bool, error) {
	want, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return false, ErrUnsupported
	}
	self := strconv.Itoa(os.Getpid())
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil || p.Name() == self {
			continue
		}
		dir := filepath.Join("/proc", p.Name(), "fd")
		fds, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if target, err := os.Readlink(filepath.Join(dir, fd.Name())); err == nil && target == want {
				return true, nil
			}
		}
	}
	return false, nil
}
