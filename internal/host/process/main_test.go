//go:build unix

package process

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/andyjmorgan/outpost/internal/host/ring"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The children in these tests are this test binary run again with childArg first: no shell, no
// real CLI, nothing looked up on the machine's PATH.
const childArg = "outpost-process-test-child"

// childLife is how long a stand-in child lives if nothing ends it, so a failed test leaves
// nothing behind for long.
const childLife = 60 * time.Second

const patience = 20 * time.Second

var self string

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == childArg {
		child(os.Args[2:])
		quit(0)
	}
	var err error
	if self, err = os.Executable(); err != nil {
		fmt.Fprintln(os.Stderr, "cannot find the test binary:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// quit ends a stand-in child at once. os.Exit would first let the race detector sleep for a
// second, in every child of a -race run.
func quit(code int) { syscall.Exit(code) }

func child(args []string) {
	go func() {
		time.Sleep(childLife)
		quit(97)
	}()
	if len(args) == 0 {
		quit(98)
	}
	switch args[0] {
	case "argv":
		_ = json.NewEncoder(os.Stdout).Encode(os.Args)
	case "env":
		env := os.Environ()
		sort.Strings(env)
		_ = json.NewEncoder(os.Stdout).Encode(env)
	case "cwd":
		wd, _ := os.Getwd()
		fmt.Println(wd)
	case "fds":
		// What every open descriptor of this process points at.
		fds := map[string]string{}
		entries, _ := os.ReadDir("/proc/self/fd")
		for _, e := range entries {
			if target, err := os.Readlink("/proc/self/fd/" + e.Name()); err == nil {
				fds[e.Name()] = target
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(fds)
	case "exit":
		fmt.Fprintln(os.Stdout, "out")
		fmt.Fprintln(os.Stderr, "err")
		code, _ := strconv.Atoi(args[1])
		quit(code)
	case "fill":
		n, _ := strconv.Atoi(args[1])
		_, _ = os.Stdout.Write([]byte(strings.Repeat("0123456789", n/10+1)[:n]))
	case "cat":
		n, _ := io.Copy(os.Stdout, os.Stdin)
		fmt.Printf("eof after %d\n", n)
	case "wait":
		fmt.Println("ready")
		select {}
	case "ignore":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
		fmt.Println("ready")
		select {}
	case "tree":
		// A child of this child, in the same process group, sharing its stdout and stderr.
		cmd := exec.Command(executable(), childArg, args[1])
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(99)
		}
		fmt.Printf("grandchild %d\n", cmd.Process.Pid)
		_ = cmd.Wait()
	case "tty":
		size := func() string {
			rows, cols, err := pty.Getsize(os.Stdin)
			if err != nil {
				return "none"
			}
			return fmt.Sprintf("%dx%d", cols, rows)
		}
		fmt.Printf("tty %s TERM=%s\n", size(), os.Getenv("TERM"))
		in := bufio.NewReader(os.Stdin)
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				fmt.Println("eof")
				return
			}
			fmt.Printf("got %q at %s\n", strings.TrimSpace(line), size())
		}
	default:
		quit(98)
	}
}

func executable() string {
	exe, err := os.Executable()
	if err != nil {
		quit(99)
	}
	return exe
}

// stand is the argv of a stand-in child in the given mode.
func stand(mode ...string) []string { return append([]string{self, childArg}, mode...) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code int, what string) {
	t.Helper()
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != code {
		t.Fatalf("%s: got %v, want an error with code %d", what, err, code)
	}
}

// manager returns a Manager whose processes are all killed when the test ends.
func manager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager()
	t.Cleanup(func() {
		for _, p := range m.List() {
			_ = p.Signal(syscall.SIGKILL)
		}
		for _, p := range m.List() {
			select {
			case <-p.Exited():
			case <-time.After(patience):
				t.Errorf("process %s (pid %d) outlived the test", p.ID, p.PID)
			}
		}
	})
	return m
}

var nextID struct {
	sync.Mutex
	n int
}

func newID() string {
	nextID.Lock()
	defer nextID.Unlock()
	nextID.n++
	return fmt.Sprintf("p%d", nextID.n)
}

// run spawns a stand-in child with an empty environment unless opts say otherwise.
func run(t *testing.T, m *Manager, o SpawnOptions, mode ...string) *Process {
	t.Helper()
	if o.ID == "" {
		o.ID = newID()
	}
	if o.Argv == nil {
		o.Argv = stand(mode...)
	}
	if o.Env == nil {
		o.Env = []string{}
	}
	p, err := m.Spawn(o)
	must(t, err)
	return p
}

func waitExit(t *testing.T, p *Process) {
	t.Helper()
	select {
	case <-p.Exited():
	case <-time.After(patience):
		t.Fatalf("process %s (pid %d) did not exit", p.ID, p.PID)
	}
}

// read follows one output stream until stop says the text so far is enough, or the stream ends.
// It reports whether the stream ended.
func read(t *testing.T, p *Process, stream string, within time.Duration, stop func(string) bool) (text string, ended bool) {
	t.Helper()
	rg := p.Ring(stream)
	if rg == nil {
		t.Fatalf("process %s has no %s stream", p.ID, stream)
	}
	deadline := time.After(within)
	var out []byte
	base, _, _ := rg.Bounds() // 0 unless the ring is small enough to have dropped its start
	for {
		data, closed, wait, err := rg.ReadAt(base+int64(len(out)), 1<<20)
		if errors.Is(err, ring.ErrTrimmed) {
			base, _, _ = rg.Bounds()
			out = nil
			continue
		}
		must(t, err)
		out = append(out, data...)
		switch {
		case len(data) > 0:
			continue
		case closed:
			return string(out), true
		case stop != nil && stop(string(out)):
			return string(out), false
		}
		select {
		case <-wait:
		case <-deadline:
			return string(out), false
		}
	}
}

// output is everything a stream carried, once the stream has ended: that is, once no process
// holds its write end any more.
func output(t *testing.T, p *Process, stream string) string {
	t.Helper()
	text, ended := read(t, p, stream, patience, nil)
	if !ended {
		t.Fatalf("%s of %s never ended (so far %q)", stream, p.ID, text)
	}
	return text
}

// waitFor follows a stream until it contains every one of the given strings.
func waitFor(t *testing.T, p *Process, stream string, subs ...string) string {
	t.Helper()
	has := func(s string) bool {
		for _, sub := range subs {
			if !strings.Contains(s, sub) {
				return false
			}
		}
		return true
	}
	text, _ := read(t, p, stream, patience, has)
	if !has(text) {
		t.Fatalf("%s of %s never showed %q (so far %q)", stream, p.ID, subs, text)
	}
	return text
}

// grandchild reads the pid a "tree" child announced, and makes sure that process is gone when
// the test ends even if the code under test left it running.
func grandchild(t *testing.T, text string) int {
	t.Helper()
	_, rest, ok := strings.Cut(text, "grandchild ")
	if !ok {
		t.Fatalf("no grandchild pid in %q", text)
	}
	line, _, _ := strings.Cut(rest, "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	must(t, err)
	t.Cleanup(func() {
		// Only ever a process that is provably one of this test's stand-ins.
		if isStandIn(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return pid
}

// isStandIn reports whether pid is a live stand-in child of these tests (Linux; elsewhere the
// child's own time limit is the safety net).
func isStandIn(pid int) bool {
	cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil || !strings.Contains(string(cmdline), childArg) {
		return false
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	// The state follows the command name's closing bracket; Z is a zombie.
	i := strings.LastIndexByte(string(stat), ')')
	return i >= 0 && i+2 < len(stat) && stat[i+2] != 'Z'
}

// conn is a connection under a channel.Mux: it keeps every notification, in order.
type conn struct {
	mu      sync.Mutex
	notes   []note
	changed chan struct{}
}

type note struct {
	method string
	params any
}

func newConn() *conn { return &conn{changed: make(chan struct{})} }

func (c *conn) Notify(method string, params any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notes = append(c.notes, note{method, params})
	close(c.changed)
	c.changed = make(chan struct{})
	return nil
}

func (c *conn) all() []note {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]note(nil), c.notes...)
}

func (c *conn) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(patience)
	for {
		c.mu.Lock()
		changed := c.changed
		c.mu.Unlock()
		if ok() {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("timed out waiting for %s; the connection carried %s", what, c.summary())
		}
	}
}

func (c *conn) summary() string {
	var b strings.Builder
	for _, n := range c.all() {
		fmt.Fprintf(&b, "\n  %s %+v", n.method, n.params)
	}
	return b.String()
}

// streamState is what one channel carried towards the client.
type streamState struct {
	base   int64 // offset of the first byte, -1 before any data
	data   string
	eof    bool
	eofAt  int64
	failed string
	acked  int64 // the last stream.ack the agent sent for it, -1 when none
}

func (c *conn) stream(t *testing.T, id *int64) streamState {
	t.Helper()
	if id == nil {
		t.Fatal("the answer names no such channel")
	}
	st := streamState{base: -1, acked: -1}
	for _, n := range c.all() {
		switch p := n.params.(type) {
		case wire.StreamDataParams:
			if p.Channel != *id {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(p.Data)
			must(t, err)
			if st.base < 0 {
				st.base = p.Offset
			}
			if p.Offset != st.base+int64(len(st.data)) {
				t.Fatalf("stream.data at offset %d after %d bytes from %d", p.Offset, len(st.data), st.base)
			}
			if st.eof {
				t.Fatal("stream.data after stream.eof")
			}
			st.data += string(raw)
		case wire.StreamEOFParams:
			if p.Channel == *id {
				st.eof, st.eofAt = true, p.Offset
			}
		case wire.StreamErrorParams:
			if p.Channel == *id {
				st.failed = p.Message
			}
		case wire.StreamACKParams:
			if p.Channel == *id {
				st.acked = p.Offset
			}
		}
	}
	return st
}

func (c *conn) exits() []wire.ProcessExitedParams {
	var out []wire.ProcessExitedParams
	for _, n := range c.all() {
		if p, ok := n.params.(wire.ProcessExitedParams); ok {
			out = append(out, p)
		}
	}
	return out
}

func (c *conn) index(match func(note) bool) int {
	for i, n := range c.all() {
		if match(n) {
			return i
		}
	}
	return -1
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
