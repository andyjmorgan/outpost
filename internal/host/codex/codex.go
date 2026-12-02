// Package codex answers codex.attach and codex.detach: a channel carrying the Codex app-server's
// JSON-RPC, one message per line, both ways. The agent never speaks the app-server protocol
// itself (the client sends initialize); it only moves messages.
//
// shared: Codex Desktop's per-host daemon. The agent runs Desktop's boot payload (BOOT, byte for
// byte from agent_runtime/codex_remote.py: start the daemon unless one already registered its
// control socket), then `codex app-server proxy`, whose stdio carries a WebSocket that the agent
// unwraps (client frames masked, fragments joined, pings answered). Every client of the daemon
// (this channel, Codex Desktop, the ChatGPT app) sees the same threads.
//
// process: a private `codex app-server --listen stdio://` that ends with the channel.
//
// The agent does not reconnect: when the exec dies the channel gets stream.error and the client
// attaches again.
package codex

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// CodexPath puts the installer's default directory first, as Desktop's payloads do.
const CodexPath = `PATH="${CODEX_INSTALL_DIR:-$HOME/.local/bin}:$PATH"; export PATH;`

// BOOT is Codex Desktop's boot payload, minus the forwarded-agent socket (codex_remote.py BOOT).
const BOOT = `if [ "${CODEX_SSH_SKIP_APP_SERVER_BOOT:-}" = "true" ]; then exit 0; fi; ` +
	`(umask 077; mkdir -p -- "${CODEX_HOME:-$HOME/.codex}/app-server-control" ` +
	`&& (pkill -9 -U "$(id -u)" -f 'codex.*[d]esktop-ssh-websocket-v0.sock' || true) ` +
	`&& : >"${CODEX_HOME:-$HOME/.codex}/app-server-control/app-server.log") ` +
	`&& { nohup codex -c features.code_mode_host=true app-server --listen unix:// ` +
	`</dev/null >"${CODEX_HOME:-$HOME/.codex}/app-server-control/app-server.log" 2>&1 & }`

// Daemons.
const (
	DaemonShared  = "shared"
	DaemonProcess = "process"
)

// Tunables (tests shorten them).
var (
	StepTimeout      = 60 * time.Second
	HandshakeTimeout = 15 * time.Second
	ConnectAttempts  = 12
	// ExitGrace is how long an app-server may take to exit once its stdout closed, or after a
	// detach, before it is killed (or, for an error message, no longer waited for).
	ExitGrace = 3 * time.Second
)

// Service holds the open attachments.
type Service struct {
	Fence fence.Fence
	Env   func() []string
	// Links gives the app-server a login-link token (nil: off).
	Links *openurl.Service

	mu       sync.Mutex
	attaches map[attachKey]*attachment
}

// attachKey names an attachment by its connection and channel. Channel ids are numbered per
// connection, so the id alone would let one connection reach, or overwrite, another's.
type attachKey struct {
	mux *channel.Mux
	id  int64
}

// Register adds codex.attach and codex.detach to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodCodexAttach, rpc.Typed(s.Attach), false)
	r.Handle(wire.MethodCodexDetach, rpc.Typed(s.Detach), false)
}

type attachment struct {
	mux    *channel.Mux
	ch     *channel.Channel
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *tail
	shared bool
	wmu    sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	// reapOnce starts the one cmd.Wait; exited closes when it returns, after exec has copied the
	// last of stderr into the tail.
	reapOnce sync.Once
	exited   chan struct{}
	// revoke drops a private app-server's login-link token.
	revoke func()
}

// tail keeps the last few KiB of stderr for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	t.mu.Unlock()
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// Attach answers codex.attach.
func (s *Service) Attach(c *rpc.Call, p *wire.CodexAttachParams) (wire.CodexAttachResult, error) {
	daemon := wire.Val(p.Daemon, DaemonShared)
	if daemon != DaemonShared && daemon != DaemonProcess {
		return wire.CodexAttachResult{}, wire.Errorf(wire.CodeBadParams, "daemon must be shared or process")
	}
	cwd, err := s.Fence.Resolve(wire.Val(p.Cwd, "~"), wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.CodexAttachResult{}, err
	}
	// The app-server gets its own login-link token (the shared daemon outlives this attach, so its
	// links are attributed to codex, not a thread). A daemon already running keeps the environment
	// it started with: BROWSER and the token take effect on its next start.
	token := s.Links.Mint("codex")
	env := hostenv.Merge(hostenv.Merge(s.Env(), p.Env), openurl.TokenEnv(token))
	bound := false
	defer func() {
		if !bound {
			s.Links.Revoke(token)
		}
	}()
	var channelID int64
	step := func(name, detail string) {
		params := wire.CodexStepParams{ID: p.ID, Daemon: &daemon, Step: name, Detail: detail}
		if channelID != 0 {
			params.Channel = wire.Ptr(channelID)
		}
		_ = c.Mux.Notify(wire.MethodCodexStep, params)
	}

	step("probe", "checking codex on this host")
	bin := hostenv.LookPath(env, "codex")
	if bin == "" {
		return wire.CodexAttachResult{}, wire.Errorf(wire.CodeNotFound, "codex is not installed on this host (not on the login PATH)")
	}
	version := hostenv.Version(env, "codex")
	if version == "" {
		version = "unknown"
	}
	step("version", version)

	ch, err := c.Mux.Open(channel.Options{Inbound: true})
	if err != nil {
		return wire.CodexAttachResult{}, err
	}
	channelID = ch.ID
	var a *attachment
	if daemon == DaemonShared {
		step("boot", "starting codex app-server, or reusing the running daemon")
		if err := boot(c.Ctx, cwd, env); err != nil {
			ch.Close()
			return wire.CodexAttachResult{}, err
		}
		// BOOT detaches the daemon (nohup, setsid): find the one that started with this token.
		if token != "" {
			if pids := openurl.FindByEnv(openurl.EnvToken, token); len(pids) > 0 {
				s.Links.Bind(token, pids[0])
				bound = true // revoked when the daemon is gone (the service sweeps)
			}
		}
		a, err = connect(c.Ctx, bin, cwd, env, func(attempt int, why string) {
			step("connect", "app-server proxy not ready ("+why+"); retrying")
		})
	} else {
		step("connect", "starting a private codex app-server")
		a, err = start(bin, []string{"app-server", "--listen", "stdio://"}, cwd, env)
	}
	if err != nil {
		ch.Close()
		return wire.CodexAttachResult{}, err
	}
	if daemon == DaemonProcess && token != "" {
		s.Links.Bind(token, a.cmd.Process.Pid)
		a.revoke = func() { s.Links.Revoke(token) }
		bound = true
	}
	a.mux, a.ch, a.shared = c.Mux, ch, daemon == DaemonShared
	a.ctx, a.cancel = context.WithCancel(context.Background())
	s.mu.Lock()
	if s.attaches == nil {
		s.attaches = map[attachKey]*attachment{}
	}
	s.attaches[attachKey{c.Mux, ch.ID}] = a
	s.mu.Unlock()
	step("ready", "app-server channel open")
	c.After(func() { s.run(a, c.Mux) })
	return wire.CodexAttachResult{Channel: ch.ID, Daemon: daemon, Version: version, PID: int64(a.cmd.Process.Pid)}, nil
}

// Detach answers codex.detach. It reaches only an attachment opened on the calling connection:
// another client's app-server is not this caller's to close.
func (s *Service) Detach(c *rpc.Call, p *wire.CodexDetachParams) (wire.OkResult, error) {
	s.mu.Lock()
	a := s.attaches[attachKey{c.Mux, p.Channel}]
	s.mu.Unlock()
	if a == nil {
		return wire.OkResult{}, wire.Errorf(wire.CodeNotFound, "no codex channel %d", p.Channel)
	}
	s.stop(a, "")
	return wire.OkResult{Ok: true}, nil
}

func boot(ctx context.Context, cwd string, env []string) error {
	ctx, cancel := context.WithTimeout(ctx, StepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", CodexPath+" "+BOOT)
	cmd.Dir, cmd.Env = cwd, env
	// The daemon BOOT starts must outlive this exec and the agent's own process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var errb tail
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return wire.Errorf(wire.CodeAgentError, "codex boot failed: %v: %s", err, errb.String())
	}
	return nil
}

func start(bin string, args []string, cwd string, env []string) (*attachment, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = cwd, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	a := &attachment{cmd: cmd, stdin: stdin, stdout: bufio.NewReaderSize(stdout, 64*1024), stderr: &tail{}, exited: make(chan struct{})}
	cmd.Stderr = a.stderr
	if err := cmd.Start(); err != nil {
		return nil, wire.Errorf(wire.CodeAgentError, "starting codex: %v", err)
	}
	return a, nil
}

// connect starts `codex app-server proxy` and upgrades it, retrying while the daemon boots.
func connect(ctx context.Context, bin, cwd string, env []string, retry func(int, string)) (*attachment, error) {
	last := ""
	for attempt := range ConnectAttempts {
		a, err := start(bin, []string{"app-server", "proxy"}, cwd, env)
		if err != nil {
			return nil, err
		}
		done := make(chan error, 1)
		go func() { done <- handshake(a.stdin, a.stdout) }()
		select {
		case err = <-done:
		case <-time.After(HandshakeTimeout):
			err = errors.New("handshake timed out")
		case <-ctx.Done():
			err = ctx.Err()
		}
		if err == nil {
			return a, nil
		}
		a.kill()
		last = err.Error()
		if e := a.stderr.String(); e != "" {
			last += ": " + e
		}
		if ctx.Err() != nil || attempt == ConnectAttempts-1 {
			break
		}
		retry(attempt+1, err.Error())
		select {
		case <-time.After(time.Duration(500+500*attempt) * time.Millisecond):
		case <-ctx.Done():
		}
	}
	return nil, wire.Errorf(wire.CodeAgentError, "could not open the app-server channel: %s", last)
}

func (a *attachment) kill() {
	if a.cmd.Process != nil {
		_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGKILL)
		_ = a.cmd.Process.Kill()
	}
	<-a.reap()
}

// reap waits for the exec once, in the background, and returns a channel closed when it has
// exited. Call it only after the last read from stdout: Wait closes that pipe.
func (a *attachment) reap() <-chan struct{} {
	a.reapOnce.Do(func() {
		go func() { _ = a.cmd.Wait(); close(a.exited) }()
	})
	return a.exited
}

func (a *attachment) send(frameOrLine []byte) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	_, err := a.stdin.Write(frameOrLine)
	return err
}

// run moves messages until the exec, the channel or the connection ends.
func (s *Service) run(a *attachment, mux *channel.Mux) {
	go func() {
		select {
		case <-mux.Done():
			s.stop(a, "")
		case <-a.ctx.Done():
		}
	}()
	go s.inbound(a)
	err := s.outbound(a)
	if errors.Is(err, io.EOF) {
		// stdout closed: the app-server is exiting. exec copies its stderr on its own goroutine
		// until Wait returns, so wait for the exit before reading the tail, or the reason can
		// miss the app-server's last words.
		select {
		case <-a.reap():
		case <-time.After(ExitGrace):
		}
		err = errors.New("codex app-server exited")
	}
	msg := err.Error()
	if e := a.stderr.String(); e != "" {
		msg += ": " + e
	}
	s.stop(a, msg)
}

// outbound copies the app-server's messages to the channel as lines.
func (s *Service) outbound(a *attachment) error {
	if !a.shared {
		buf := make([]byte, wire.StreamChunk)
		for {
			n, err := a.stdout.Read(buf)
			if n > 0 {
				if werr := a.ch.Write(a.ctx, buf[:n]); werr != nil {
					return werr
				}
			}
			if err != nil {
				return err
			}
		}
	}
	parser := &frameParser{r: a.stdout}
	for {
		f, err := parser.next()
		if err != nil {
			return err
		}
		switch f.op {
		case opText, opBinary:
			line := append(bytes.TrimRight(f.payload, "\r\n"), '\n')
			if err := a.ch.Write(a.ctx, line); err != nil {
				return err
			}
		case opPing:
			if err := a.send(maskFrame(f.payload, opPong)); err != nil {
				return err
			}
		case opClose:
			return errors.New("codex app-server closed the connection")
		}
	}
}

// inbound copies the channel's lines to the app-server (one masked text frame per line).
func (s *Service) inbound(a *attachment) {
	var pending []byte
	for {
		data, err := a.ch.Read(a.ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.stop(a, "")
			}
			return
		}
		if !a.shared {
			if a.send(data) != nil {
				return
			}
			a.ch.Ack(len(data))
			continue
		}
		pending = append(pending, data...)
		for {
			i := bytes.IndexByte(pending, '\n')
			if i < 0 {
				break
			}
			line := bytes.TrimRight(pending[:i], "\r")
			if len(bytes.TrimSpace(line)) > 0 {
				if a.send(maskFrame(line, opText)) != nil {
					return
				}
			}
			pending = pending[i+1:]
		}
		if len(pending) > MessageLimit {
			s.stop(a, "a message over 64 MiB without a newline")
			return
		}
		a.ch.Ack(len(data))
	}
}

// stop ends an attachment once: with a reason the channel fails with it (stream.error), without
// one (detach, eof from the client, socket gone) it closes quietly.
func (s *Service) stop(a *attachment, reason string) {
	a.once.Do(func() {
		s.mu.Lock()
		delete(s.attaches, attachKey{a.mux, a.ch.ID})
		s.mu.Unlock()
		if reason != "" {
			a.ch.Fail(wire.CodeAgentError, reason)
		} else {
			_ = a.ch.CloseWrite()
			a.ch.Close()
		}
		a.cancel()
		go func() {
			if a.shared {
				_ = a.send(maskFrame(nil, opClose))
			}
			_ = a.stdin.Close()
			select {
			case <-a.reap():
			case <-time.After(ExitGrace):
				_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGKILL)
				<-a.reap()
			}
			if a.revoke != nil {
				a.revoke()
			}
		}()
	})
}

// Close ends every attachment (agent shutdown).
func (s *Service) Close() {
	s.mu.Lock()
	all := make([]*attachment, 0, len(s.attaches))
	for _, a := range s.attaches {
		all = append(all, a)
	}
	s.mu.Unlock()
	for _, a := range all {
		s.stop(a, "")
	}
}
