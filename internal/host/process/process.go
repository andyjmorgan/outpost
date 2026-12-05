// Package process runs the host's processes and terminals for paired clients.
//
// A process outlives the socket that started it. Its output goes into a ring buffer per stream
// (stdout and stderr, or one tty for a pty), addressed by absolute byte offsets; an Attachment
// forwards the rings to channels on one connection and feeds its stdin channel back. When the
// socket drops the attachment ends and the process keeps running; process.reattach opens new
// channels on the next connection and replays from the offsets the client had reached.
//
// On Windows a pty is a pseudo console (internal/host/conpty), each process runs in a Job Object
// of its own (internal/host/procgroup) so ending it ends all it started, and of the signals only
// those whose effect is to end a process can be sent.
package process

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/ring"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Defaults.
const (
	// RingBytes is how much of each stream stays replayable.
	RingBytes = 16 * 1024 * 1024
	// KeepExited is how many exited processes stay listed for a late reattach.
	KeepExited = 64
	readChunk  = 32 * 1024
)

// Kinds.
const (
	KindProcess  = "process"
	KindTerminal = "terminal"
)

// Stream names.
const (
	Stdout = "stdout"
	Stderr = "stderr"
	TTY    = "tty"
	Stdin  = "stdin"
)

// Size is a terminal size.
type Size struct{ Cols, Rows uint16 }

// SpawnOptions describe one process.
type SpawnOptions struct {
	ID, Kind string
	Argv     []string
	Cwd      string
	// Env is the child's whole environment.
	Env []string
	// PTY runs the child on a pseudo-terminal of this size (one tty stream, always with input).
	PTY *Size
	// Stdin gives a non-pty child a stdin pipe (otherwise /dev/null).
	Stdin bool
	// Links, when set, gives the child its own login-link token, attributed to LinkHint
	// (claude:<sessionId>, terminal:<id>, process:<id>); SpawnAttached mints and binds it.
	Links    *openurl.Service
	LinkHint string
}

// Manager holds every process of this agent run.
type Manager struct {
	RingBytes  int
	KeepExited int
	// TerminalIdle kills a terminal with no input or output for this long (0: never).
	TerminalIdle time.Duration

	mu     sync.Mutex
	procs  map[string]*Process
	order  []string // exited, oldest first
	onExit []func(*Process)
}

// NewManager returns an empty manager with the default limits.
func NewManager() *Manager {
	return &Manager{RingBytes: RingBytes, KeepExited: KeepExited, procs: map[string]*Process{}}
}

// OnExit registers f to run when any process exits (the Claude session registry uses it).
func (m *Manager) OnExit(f func(*Process)) {
	m.mu.Lock()
	m.onExit = append(m.onExit, f)
	m.mu.Unlock()
}

// Process is one child.
type Process struct {
	ID, Kind  string
	Argv      []string
	Cwd       string
	PTY       bool
	PID       int
	StartedAt time.Time

	streams []string
	rings   map[string]*ring.Ring
	// path is the program that was started, as it was found.
	path string
	// wait waits for the child to exit (cmd.Wait, or the pseudo console's process on Windows).
	wait func() (*os.ProcessState, error)
	ptmx ptyMaster
	// ptyMu keeps a resize from using the terminal while it is being closed at exit.
	ptyMu sync.Mutex
	stdin io.WriteCloser

	inMu        sync.Mutex
	stdinPos    int64
	stdinClosed bool

	exited   chan struct{}
	mu       sync.Mutex
	exitCode int
	signal   string
	exitedAt time.Time

	lastActive atomic.Int64 // unix nanoseconds of the last input or output

	attMu sync.Mutex
	att   *Attachment
}

// Spawn starts a process.
func (m *Manager) Spawn(o SpawnOptions) (*Process, error) {
	if o.ID == "" {
		return nil, wire.Errorf(wire.CodeBadParams, "id must be a non-empty string")
	}
	if len(o.Argv) == 0 || o.Argv[0] == "" {
		return nil, wire.Errorf(wire.CodeBadParams, "argv must name a command")
	}
	if o.Kind == "" {
		o.Kind = KindProcess
	}
	m.mu.Lock()
	if _, taken := m.procs[o.ID]; taken {
		m.mu.Unlock()
		return nil, wire.Errorf(wire.CodeConflict, "process id %s is already in use", o.ID)
	}
	// Reserve the id while starting.
	m.procs[o.ID] = nil
	m.mu.Unlock()

	p, err := m.start(o)
	m.mu.Lock()
	if err != nil {
		delete(m.procs, o.ID)
	} else {
		m.procs[o.ID] = p
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	go m.reap(p)
	return p, nil
}

func (m *Manager) start(o SpawnOptions) (*Process, error) {
	// The child's PATH (the login environment) decides, as a shell would; the agent's own is the
	// fallback, and a name with a slash is taken as it is.
	path := lookPathIn(o.Argv[0], o.Env)
	if path == "" {
		var err error
		if path, err = exec.LookPath(o.Argv[0]); err != nil {
			return nil, wire.Errorf(wire.CodeBadParams, "spawn failed: %s: executable not found", o.Argv[0])
		}
	}
	// Env is the child's whole environment. exec.Cmd reads nil as "inherit this process's", which
	// would hand the child everything the agent itself was started with; nothing given is nothing.
	env := o.Env
	if env == nil {
		env = []string{}
	}
	cmd := &exec.Cmd{Path: path, Args: o.Argv, Dir: o.Cwd, Env: env}
	p := &Process{
		ID: o.ID, Kind: o.Kind, Argv: append([]string(nil), o.Argv...), Cwd: o.Cwd, PTY: o.PTY != nil, path: path,
		rings: map[string]*ring.Ring{}, exited: make(chan struct{}), StartedAt: time.Now().UTC(),
	}
	var pumps []func()
	if o.PTY != nil {
		ptmx, pid, wait, err := startPTY(cmd, *o.PTY)
		if err != nil {
			return nil, wire.Errorf(wire.CodeAgentError, "spawn failed: %v", err)
		}
		p.ptmx, p.stdin, p.wait, p.PID = ptmx, ptmx, wait, pid
		p.streams = []string{TTY}
		p.rings[TTY] = ring.New(m.RingBytes)
		pumps = append(pumps, func() { pump(ptyCloser{ptmx, &p.ptyMu}, p.rings[TTY], p.touch) })
	} else {
		// Its own session (Unix) or job (Windows), so a signal or a kill reaches all it starts.
		procgroup.OwnSession(cmd)
		var closeAfterStart []*os.File
		var parentEnds []*os.File
		cleanup := func() {
			for _, f := range append(closeAfterStart, parentEnds...) {
				_ = f.Close()
			}
		}
		for _, name := range []string{Stdout, Stderr} {
			r, w, err := os.Pipe()
			if err != nil {
				cleanup()
				return nil, wire.Errorf(wire.CodeAgentError, "spawn failed: %v", err)
			}
			closeAfterStart, parentEnds = append(closeAfterStart, w), append(parentEnds, r)
			if name == Stdout {
				cmd.Stdout = w
			} else {
				cmd.Stderr = w
			}
			p.streams = append(p.streams, name)
			p.rings[name] = ring.New(m.RingBytes)
			rr, rg := r, p.rings[name]
			pumps = append(pumps, func() { pump(rr, rg, p.touch) })
		}
		if o.Stdin {
			r, w, err := os.Pipe()
			if err != nil {
				cleanup()
				return nil, wire.Errorf(wire.CodeAgentError, "spawn failed: %v", err)
			}
			closeAfterStart, parentEnds = append(closeAfterStart, r), append(parentEnds, w)
			cmd.Stdin = r
			p.stdin = w
		} else {
			p.stdinClosed = true
		}
		if err := cmd.Start(); err != nil {
			cleanup()
			return nil, wire.Errorf(wire.CodeAgentError, "spawn failed: %v", err)
		}
		procgroup.Started(cmd)
		for _, f := range closeAfterStart {
			_ = f.Close()
		}
		p.PID = cmd.Process.Pid
		p.wait = func() (*os.ProcessState, error) { err := cmd.Wait(); return cmd.ProcessState, err }
	}
	// Each pump closes its reader at the end of its stream (for a pty, the master after the
	// last slave closed).
	for _, f := range pumps {
		go f()
	}
	return p, nil
}

// ptyCloser closes a terminal under the lock Resize holds.
type ptyCloser struct {
	ptyMaster
	mu *sync.Mutex
}

func (c ptyCloser) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ptyMaster.Close()
}

func pump(r io.ReadCloser, rg *ring.Ring, touch func()) {
	defer rg.Close()
	defer r.Close()
	buf := make([]byte, readChunk)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			rg.Write(buf[:n])
			touch()
		}
		if err != nil {
			// EOF on a pipe; EIO on a pty master once the last slave closed.
			return
		}
	}
}

// LookPath finds name on env's PATH ("" when it is not there, or when name has a slash).
func LookPath(name string, env []string) string { return lookPathIn(name, env) }

func lookPathIn(name string, env []string) string {
	if hostenv.IsPath(name) {
		return ""
	}
	return hostenv.LookPath(env, name)
}

func (m *Manager) reap(p *Process) {
	st, err := p.wait()
	if p.ptmx != nil {
		// On Windows the pseudo console's output ends only once it is closed.
		p.ptyMu.Lock()
		p.ptmx.Hangup()
		p.ptyMu.Unlock()
	}
	p.mu.Lock()
	p.exitedAt = time.Now().UTC()
	p.exitCode = 0
	if st != nil {
		p.exitCode = st.ExitCode()
		if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			p.exitCode = -1
			p.signal = signalName(ws.Signal())
		}
	} else if err != nil {
		p.exitCode = -1
	}
	p.mu.Unlock()
	if p.stdin != nil && p.ptmx == nil {
		p.inMu.Lock()
		p.stdinClosed = true
		_ = p.stdin.Close()
		p.inMu.Unlock()
	}
	close(p.exited)
	m.mu.Lock()
	hooks := append([]func(*Process){}, m.onExit...)
	m.order = append(m.order, p.ID)
	for len(m.order) > m.KeepExited {
		delete(m.procs, m.order[0])
		m.order = m.order[1:]
	}
	m.mu.Unlock()
	for _, f := range hooks {
		f(p)
	}
}

// Get returns a process by id (404 when unknown).
func (m *Manager) Get(id string) (*Process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.procs[id]; p != nil {
		return p, nil
	}
	return nil, wire.Errorf(wire.CodeNotFound, "no such process: %s", id)
}

// List returns every process, oldest first.
func (m *Manager) List() []*Process {
	m.mu.Lock()
	out := make([]*Process, 0, len(m.procs))
	for _, p := range m.procs {
		if p != nil {
			out = append(out, p)
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// Shutdown signals every running process's group with TERM, then KILL after grace.
func (m *Manager) Shutdown(grace time.Duration) {
	var live []*Process
	for _, p := range m.List() {
		if p.Running() {
			live = append(live, p)
			_ = p.Signal(syscall.SIGTERM)
		}
	}
	// A process is its whole group: a leader that went on TERM may leave behind what it started,
	// still running and ignoring TERM. So wait for the groups to empty, not only their leaders,
	// and KILL what is left of each at the deadline.
	deadline := time.After(grace)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		left := false
		for _, p := range live {
			left = left || p.Running() || groupLeft(p.PID)
		}
		if !left {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			for _, p := range live {
				_ = signalGroup(p.PID, syscall.SIGKILL)
			}
			return
		}
	}
}

// Exited is closed when the process has exited.
func (p *Process) Exited() <-chan struct{} { return p.exited }

// Running reports whether the process is still running.
func (p *Process) Running() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// ExitStatus returns the exit code (-1 for a signal) and the signal name, once exited.
func (p *Process) ExitStatus() (code int, signal string, exited bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitCode, p.signal, !p.exitedAt.IsZero()
}

// Streams lists the output stream names (stdout and stderr, or tty).
func (p *Process) Streams() []string { return p.streams }

// Ring returns an output stream's ring.
func (p *Process) Ring(stream string) *ring.Ring { return p.rings[stream] }

// HasStdin reports whether the process takes input (a stdin pipe still open, or a pty).
func (p *Process) HasStdin() bool {
	p.inMu.Lock()
	defer p.inMu.Unlock()
	return p.stdin != nil && !p.stdinClosed
}

// StdinPos is how many bytes of input have been written.
func (p *Process) StdinPos() int64 {
	p.inMu.Lock()
	defer p.inMu.Unlock()
	return p.stdinPos
}

// WriteStdin writes data. With offset set it is idempotent: bytes before the stdin position are
// skipped (a resend after a reconnect); an offset past the position is refused.
func (p *Process) WriteStdin(data []byte, offset *int64) (applied int, pos int64, err error) {
	p.inMu.Lock()
	defer p.inMu.Unlock()
	if p.stdin == nil || p.stdinClosed {
		return 0, p.stdinPos, wire.Errorf(wire.CodeConflict, "process %s has no open stdin", p.ID)
	}
	if offset != nil {
		if *offset < 0 || *offset > p.stdinPos {
			return 0, p.stdinPos, wire.Errorf(wire.CodeBadParams, "offset %d is past the stdin position %d", *offset, p.stdinPos)
		}
		skip := p.stdinPos - *offset
		if skip >= int64(len(data)) {
			return 0, p.stdinPos, nil
		}
		data = data[skip:]
	}
	n, err := p.stdin.Write(data)
	p.stdinPos += int64(n)
	p.touch()
	if err != nil {
		return n, p.stdinPos, wire.Errorf(wire.CodeConflict, "stdin of %s is closed: %v", p.ID, err)
	}
	return n, p.stdinPos, nil
}

// CloseStdin closes the stdin pipe. For a pty it sends the terminal's EOF character (^D).
func (p *Process) CloseStdin() error {
	p.inMu.Lock()
	defer p.inMu.Unlock()
	if p.stdin == nil {
		return wire.Errorf(wire.CodeConflict, "process %s has no stdin", p.ID)
	}
	if p.ptmx != nil {
		_, err := p.ptmx.Write([]byte{4})
		return err
	}
	if p.stdinClosed {
		return nil
	}
	p.stdinClosed = true
	return p.stdin.Close()
}

// Resize sets a pty's size.
func (p *Process) Resize(cols, rows uint16) error {
	if p.ptmx == nil {
		return wire.Errorf(wire.CodeConflict, "process %s has no pty", p.ID)
	}
	if !p.Running() {
		return wire.Errorf(wire.CodeConflict, "process %s has exited", p.ID)
	}
	p.ptyMu.Lock()
	err := p.ptmx.Resize(cols, rows)
	p.ptyMu.Unlock()
	if err != nil {
		return wire.Errorf(wire.CodeAgentError, "resize failed: %v", err)
	}
	return nil
}

// Signal signals the process's group (it runs in its own session). On Windows only the signals
// that end a process mean anything there, and they end its job; the others are refused (see
// signal_windows.go).
func (p *Process) Signal(sig syscall.Signal) error {
	if !p.Running() {
		return nil
	}
	return signalGroup(p.PID, sig)
}

// Offsets returns the end of each output stream and the stdin position.
func (p *Process) Offsets() wire.ProcessOffsets {
	var o wire.ProcessOffsets
	for _, s := range p.streams {
		setOffset(&o, s, p.rings[s].End())
	}
	if p.stdin != nil {
		o.Stdin = wire.Ptr(p.StdinPos())
	}
	return o
}

// Info describes the process for process.list.
func (p *Process) Info() wire.ProcessInfo {
	info := wire.ProcessInfo{
		ID: p.ID, Kind: p.Kind, Command: p.Argv[0], Argv: p.Argv, Cwd: p.Cwd, PID: int64(p.PID), Pty: p.PTY,
		Running: p.Running(), StartedAt: p.StartedAt.Format(time.RFC3339Nano), Attached: p.Attached(), Offsets: p.Offsets(),
	}
	if code, _, exited := p.ExitStatus(); exited {
		info.ExitCode = wire.Ptr(int64(code))
		p.mu.Lock()
		info.ExitedAt = wire.Ptr(p.exitedAt.Format(time.RFC3339Nano))
		p.mu.Unlock()
	}
	return info
}

func setOffset(o *wire.ProcessOffsets, stream string, v int64) {
	switch stream {
	case Stdout:
		o.Stdout = wire.Ptr(v)
	case Stderr:
		o.Stderr = wire.Ptr(v)
	case TTY:
		o.TTY = wire.Ptr(v)
	case Stdin:
		o.Stdin = wire.Ptr(v)
	}
}

func getOffset(o *wire.ProcessOffsets, stream string) int64 {
	if o == nil {
		return 0
	}
	switch stream {
	case Stdout:
		return wire.Val(o.Stdout, 0)
	case Stderr:
		return wire.Val(o.Stderr, 0)
	case TTY:
		return wire.Val(o.TTY, 0)
	}
	return 0
}

// ParseSignal reads TERM, SIGTERM, term or 15 (empty is TERM).
func ParseSignal(s string) (syscall.Signal, error) {
	if s == "" {
		return syscall.SIGTERM, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65 {
		return syscall.Signal(n), nil
	}
	name := strings.TrimPrefix(strings.ToUpper(s), "SIG")
	if sig, ok := signals[name]; ok {
		return sig, nil
	}
	return 0, wire.Errorf(wire.CodeBadParams, "unknown signal %q", s)
}

func signalName(sig syscall.Signal) string {
	for name, s := range signals {
		if s == sig {
			return name
		}
	}
	return fmt.Sprintf("%d", int(sig))
}
