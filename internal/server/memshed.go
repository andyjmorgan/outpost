package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

// Near its memory limit a process refuses new machine and client sockets with 503, the answer
// a restarting process gives, and keeps the ones it has. Machines and clients already try
// again on a 503, and with more than one process the next try can land on one with room.
// Without this the process grows until the kernel kills it and every socket on it drops at
// once (issue #443).

// DefaultMemoryShed is the share of the memory limit at which a process starts refusing new
// sockets, unless Server.MemoryShed says otherwise.
const DefaultMemoryShed = 0.85

// memoryResume is how far under the threshold use must fall before new sockets are taken
// again, so a process sitting at the line does not flip on every sample.
const memoryResume = 0.05

// memorySampleEvery is how often use is read: two small files, or the runtime's own counters.
const memorySampleEvery = time.Second

// shedRetryAfter is the Retry-After sent with a refusal. The agent and the apps keep their own
// backoff; this is for anything else.
const shedRetryAfter = "5"

const (
	shedMachine = iota
	shedClient
	shedKinds
)

var shedKindNames = [shedKinds]string{"machine", "client"}

// ParseMemoryShed reads OUTPOST_MEMORY_SHED: a percentage of the memory limit from 1 to 99
// ("85" or "85%"), or off ("off", "false", "no", "0"). Empty is the default.
func ParseMemoryShed(v string) (float64, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "":
		return DefaultMemoryShed, nil
	case "off", "false", "no", "0":
		return 0, nil
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil || n < 1 || n > 99 {
		return 0, fmt.Errorf("memory shed threshold %q: want a percentage from 1 to 99, or off", v)
	}
	return n / 100, nil
}

// memoryUse is one reading: bytes in use, the limit, and where both came from.
type memoryUse struct {
	used, limit uint64
	source      string
}

// errNoMemoryLimit is a process with neither a cgroup limit nor GOMEMLIMIT: nothing to shed by.
var errNoMemoryLimit = errors.New("no memory limit: neither a cgroup v2 limit nor GOMEMLIMIT is set")

// readMemory reads the container's limit and use from cgroup v2 under dir, and falls back to
// the Go runtime's own memory against GOMEMLIMIT.
func readMemory(dir string) (memoryUse, error) {
	if u, ok := readCgroupMemory(dir); ok {
		return u, nil
	}
	limit := debug.SetMemoryLimit(-1)
	if limit <= 0 || limit == math.MaxInt64 {
		return memoryUse{}, errNoMemoryLimit
	}
	return memoryUse{used: goMemory(), limit: uint64(limit), source: "GOMEMLIMIT"}, nil
}

// readCgroupMemory reads memory.max and the working set, which is memory.current less the page
// cache the kernel can drop first (inactive_file), as the kubelet counts it. False without a
// cgroup v2 limit.
func readCgroupMemory(dir string) (memoryUse, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "memory.max"))
	if err != nil {
		return memoryUse{}, false
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || limit == 0 {
		// "max": no limit.
		return memoryUse{}, false
	}
	raw, err = os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return memoryUse{}, false
	}
	current, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return memoryUse{}, false
	}
	if stat, err := os.ReadFile(filepath.Join(dir, "memory.stat")); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(stat))
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "inactive_file "); ok {
				if n, err := strconv.ParseUint(v, 10, 64); err == nil {
					current -= min(n, current)
				}
				break
			}
		}
	}
	return memoryUse{used: current, limit: limit, source: "cgroup"}, true
}

// goMemory is the memory GOMEMLIMIT counts: everything the runtime holds less what it has
// given back to the system.
func goMemory() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	total, released := s[0].Value.Uint64(), s[1].Value.Uint64()
	return total - min(released, total)
}

// shouldShed decides from one reading whether the process refuses new sockets: from the
// threshold up, and once refusing, until use falls memoryResume under it.
func shouldShed(shedding bool, used, limit uint64, threshold float64) bool {
	if threshold <= 0 || limit == 0 {
		return false
	}
	share := float64(used) / float64(limit)
	if shedding {
		return share >= threshold-memoryResume
	}
	return share >= threshold
}

// RunMemoryGuard samples memory until ctx ends and turns refusing new sockets on and off.
// It returns at once when Server.MemoryShed is zero or the process has no limit to keep under.
func (s *Server) RunMemoryGuard(ctx context.Context) {
	if s.MemoryShed <= 0 {
		s.logf("memory: refusing new sockets near the limit is off")
		return
	}
	read := s.readMemory
	if read == nil {
		read = func() (memoryUse, error) { return readMemory("/sys/fs/cgroup") }
	}
	u, err := read()
	if err != nil {
		s.logf("memory: not refusing new sockets near the limit: %v", err)
		return
	}
	s.logf("memory: refusing new sockets from %.0f%% of %d MiB (%s)", s.MemoryShed*100, u.limit>>20, u.source)
	t := time.NewTicker(memorySampleEvery)
	defer t.Stop()
	for {
		s.sampleMemory(u)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if u, err = read(); err != nil {
			// A reading that fails says nothing: keep what the last one decided.
			continue
		}
	}
}

// sampleMemory applies one reading, and logs when refusing starts and stops. While refusing,
// each reading also cuts back the account with the most waiting in the relay's queues, so the
// account using the memory loses its channels before anyone else is turned away for long.
func (s *Server) sampleMemory(u memoryUse) {
	was := s.shedding.Load()
	now := shouldShed(was, u.used, u.limit, s.MemoryShed)
	if now {
		if held := s.queues().evictHeaviest(shedEvictFloor); held > 0 {
			s.logf("memory: closed the channels of the account with the most waiting (%d MiB)", held>>20)
		}
	}
	if now == was {
		return
	}
	s.shedding.Store(now)
	pct := 100 * float64(u.used) / float64(u.limit)
	if now {
		s.logf("memory: %d of %d MiB (%.0f%%) in use: refusing new machines and clients until under %.0f%%",
			u.used>>20, u.limit>>20, pct, (s.MemoryShed-memoryResume)*100)
		return
	}
	s.logf("memory: %d of %d MiB (%.0f%%) in use: taking new connections again (refused so far: %d machines, %d clients)",
		u.used>>20, u.limit>>20, pct, s.stats.shed[shedMachine].Load(), s.stats.shed[shedClient].Load())
}

// shed refuses a new socket while the process is near its memory limit: 503 with Retry-After,
// before anything is spent, as a restarting process answers. True when it refused.
func (s *Server) shed(w http.ResponseWriter, kind int) bool {
	if !s.shedding.Load() {
		return false
	}
	s.stats.shed[kind].Add(1)
	w.Header().Set("Retry-After", shedRetryAfter)
	http.Error(w, "this server is busy: try again", http.StatusServiceUnavailable)
	return true
}
