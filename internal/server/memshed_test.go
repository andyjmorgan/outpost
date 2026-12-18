package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

func TestParseMemoryShed(t *testing.T) {
	for in, want := range map[string]float64{
		"": DefaultMemoryShed, "85": 0.85, " 90% ": 0.9, "1": 0.01, "99": 0.99, "72.5": 0.725,
		"off": 0, "OFF": 0, "false": 0, "no": 0, "0": 0,
	} {
		if got, err := ParseMemoryShed(in); err != nil || got != want {
			t.Errorf("ParseMemoryShed(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"100", "0.85", "-5", "lots", "85%%"} {
		if _, err := ParseMemoryShed(in); err == nil {
			t.Errorf("ParseMemoryShed(%q) took it", in)
		}
	}
}

func TestShouldShedStartsAtTheThresholdAndStopsUnderIt(t *testing.T) {
	const limit = 1000
	for _, c := range []struct {
		shedding  bool
		used      uint64
		threshold float64
		want      bool
	}{
		{false, 849, 0.85, false},
		{false, 850, 0.85, true},
		{false, 990, 0.85, true},
		// Once refusing, it goes on until use is five points under.
		{true, 849, 0.85, true},
		{true, 801, 0.85, true},
		{true, 800, 0.85, true},
		{true, 799, 0.85, false},
		// Off, or nothing to measure against.
		{false, 999, 0, false},
		{true, 999, 0, false},
	} {
		if got := shouldShed(c.shedding, c.used, limit, c.threshold); got != c.want {
			t.Errorf("shouldShed(%t, %d/%d, %v) = %t, want %t", c.shedding, c.used, limit, c.threshold, got, c.want)
		}
	}
	if shouldShed(false, 10, 0, 0.85) {
		t.Error("shed with no limit")
	}
}

func writeCgroup(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestReadMemoryFromCgroup(t *testing.T) {
	// The working set: memory.current less inactive_file, as the kubelet counts it.
	dir := writeCgroup(t, map[string]string{
		"memory.max":     "536870912\n",
		"memory.current": "500000000\n",
		"memory.stat":    "anon 300000000\nfile 200000000\nactive_file 50000000\ninactive_file 150000000\n",
	})
	u, err := readMemory(dir)
	if err != nil || u.source != "cgroup" || u.limit != 536870912 || u.used != 350000000 {
		t.Fatalf("got %+v, %v", u, err)
	}
	// Without memory.stat, all of memory.current counts.
	dir = writeCgroup(t, map[string]string{"memory.max": "1000", "memory.current": "900"})
	if u, err = readMemory(dir); err != nil || u.used != 900 || u.limit != 1000 {
		t.Fatalf("no memory.stat: %+v, %v", u, err)
	}
}

func TestReadMemoryFallsBackToGOMEMLIMIT(t *testing.T) {
	unlimited := writeCgroup(t, map[string]string{"memory.max": "max\n", "memory.current": "123\n"})
	old := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(old)

	// No cgroup limit and no GOMEMLIMIT: nothing to keep under.
	debug.SetMemoryLimit(math.MaxInt64)
	for _, dir := range []string{unlimited, t.TempDir()} {
		if _, err := readMemory(dir); !errors.Is(err, errNoMemoryLimit) {
			t.Fatalf("%s: want errNoMemoryLimit, got %v", dir, err)
		}
	}
	debug.SetMemoryLimit(4 << 30)
	u, err := readMemory(unlimited)
	if err != nil || u.source != "GOMEMLIMIT" || u.limit != 4<<30 || u.used == 0 || u.used > u.limit {
		t.Fatalf("got %+v, %v", u, err)
	}
}

func TestSamplingTurnsSheddingOnAndOff(t *testing.T) {
	var logs []string
	s := &Server{MemoryShed: 0.85, Logf: func(f string, a ...any) { logs = append(logs, f) }}
	steps := []struct {
		used uint64
		want bool
	}{{500, false}, {860, true}, {830, true}, {790, false}, {840, false}, {850, true}}
	for i, st := range steps {
		s.sampleMemory(memoryUse{used: st.used << 20, limit: 1000 << 20})
		if got := s.shedding.Load(); got != st.want {
			t.Fatalf("step %d (%d MiB): shedding %t, want %t", i, st.used, got, st.want)
		}
	}
	// One line when refusing starts and one when it stops, and nothing in between.
	if len(logs) != 3 || !strings.Contains(logs[0], "refusing") || !strings.Contains(logs[1], "again") || !strings.Contains(logs[2], "refusing") {
		t.Fatalf("logs: %q", logs)
	}
}

func TestRunMemoryGuardFollowsTheReadings(t *testing.T) {
	var used atomic.Uint64
	used.Store(100)
	s := &Server{MemoryShed: 0.85, readMemory: func() (memoryUse, error) {
		return memoryUse{used: used.Load(), limit: 1000, source: "test"}, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.RunMemoryGuard(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for s.shedding.Load() != want {
			if time.Now().After(deadline) {
				t.Fatalf("shedding never became %t", want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	used.Store(900)
	waitFor(true)
	used.Store(500)
	waitFor(false)

	// Off: returns at once and never refuses.
	off := &Server{MemoryShed: 0, readMemory: func() (memoryUse, error) { return memoryUse{used: 999, limit: 1000}, nil }}
	off.RunMemoryGuard(context.Background())
	if off.shedding.Load() {
		t.Fatal("shedding while off")
	}
	// No limit to keep under: returns at once.
	none := &Server{MemoryShed: 0.85, readMemory: func() (memoryUse, error) { return memoryUse{}, errNoMemoryLimit }}
	none.RunMemoryGuard(context.Background())
}

func TestSheddingRefusesNewSocketsAndKeepsTheOpenOnes(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box2"}`)
	if _, code := h.host("host:alice", "box1"); code != 101 {
		t.Fatalf("box1: %d", code)
	}
	time.Sleep(50 * time.Millisecond)
	open, code := openMux(t, srv.URL, h.ticket("web:alice"), nil)
	if open == nil {
		t.Fatalf("client socket: %d", code)
	}

	s.shedding.Store(true)

	// A new machine socket: 503 with Retry-After, before anything is claimed.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/hosts/connect",
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Device-Id": {"box2"}, "Authorization": {"Bearer host:alice"}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("new machine while shedding: %v %+v", err, resp)
	}
	// A bad token is still a 401 first, as while draining.
	if _, code := h.host("host:", "box2"); code != http.StatusUnauthorized {
		t.Fatalf("bad token while shedding: %d", code)
	}
	// A new client socket: 503, and the ticket is not spent.
	ticket := h.ticket("web:alice")
	if got := h.client(ticket, "box1"); got != "http_503" {
		t.Fatalf("new client while shedding: %s", got)
	}
	if s.stats.shed[shedMachine].Load() != 1 || s.stats.shed[shedClient].Load() != 1 {
		t.Fatalf("refusals: %d machines, %d clients", s.stats.shed[shedMachine].Load(), s.stats.shed[shedClient].Load())
	}

	// What was open stays open: the machine is still here and the open client socket can
	// still reach it.
	if n := s.connections().Devices; n != 1 {
		t.Fatalf("machines connected while shedding: %d", n)
	}
	open.dial(browserChannel, "box1")
	select {
	case b := <-open.frames:
		if _, kind, reason, _ := sc.SplitFrame(b); kind == sc.KindClose {
			t.Fatalf("dial on an open socket refused: %s", reason)
		}
	case err := <-open.closed:
		t.Fatalf("open client socket closed: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	// Back under: the same ticket opens, and machines connect.
	s.shedding.Store(false)
	if got := h.client(ticket, "box1"); got != "open" {
		t.Fatalf("the refused ticket afterwards: %s", got)
	}
	if _, code := h.host("host:alice", "box2"); code != 101 {
		t.Fatalf("new machine afterwards: %d", code)
	}
}
