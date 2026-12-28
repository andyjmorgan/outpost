// Command outpost-host is the Outpost host agent: it runs on your machine as you, keeps
// one outbound WebSocket to the control plane, and serves coding sessions, files, git and
// terminals to your trusted browsers over end-to-end encrypted channels.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/config"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/enrol"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/install"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/storeversion"
	"github.com/andyjmorgan/outpost/internal/host/update"
	"github.com/andyjmorgan/outpost/internal/host/usersock"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// version is set at build time: -ldflags "-X main.version=v0.1.42". A release build carries a
// vMAJOR.MINOR.PATCH version and keeps itself current; anything else is a development build.
var version = "dev"

const usage = `outpost-host: the Outpost host agent

Usage:
  outpost-host enrol      sign this machine in (device code) and register it
  outpost-host install    run the agent as a user service (systemd --user / launchd / Task Scheduler)
  outpost-host run        run the agent in the foreground
  outpost-host config     set local options on the running host (--wire-log=true or --wire-log=false)
  outpost-host browsers   list the browsers this machine trusts; "browsers forget <id>" ends one
  outpost-host status     enrolment, service, connection and update state
  outpost-host update     install the newest release now and restart the service (--check: only look; --rollback: go back; --force: even while a session waits on you)
  outpost-host logs       the service's log (-f to follow)
  outpost-host unenrol    revoke the sign-in, remove the service and local state
  outpost-host uninstall  remove the service and the installed binaries
  outpost-host version

Environment: OUTPOST_CONTROL_PLANE, OUTPOST_ISSUER, OUTPOST_CONFIG_DIR (default ~/.config/outpost-host,
or %LOCALAPPDATA%\outpost-host on Windows),
OUTPOST_UPDATE=off (no automatic updates), OUTPOST_UPDATE_SOURCE (server or github),
OUTPOST_WIRE_LOG=1 (keep session wire logs on this machine).
Run "outpost-host <command> -h" for a command's flags.
`

func main() {
	if code, ok := openurl.RunAsShim(); ok {
		os.Exit(code)
	}
	log.SetFlags(log.LstdFlags | log.LUTC)
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "enrol", "enroll":
		err = cmdEnrol(args)
	case "run":
		err = cmdRun(args)
	case "config":
		err = cmdConfig(args)
	case "install":
		err = cmdInstall(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "browsers":
		err = cmdBrowsers(args)
	case "status":
		err = cmdStatus(args)
	case "update":
		err = cmdUpdate(args)
	case "logs":
		err = cmdLogs(args)
	case "unenrol", "unenroll":
		err = cmdUnenrol(args)
	case "mcp":
		// The on-device Outpost MCP server, as a session's harness starts it (internal).
		err = cmdMCP(args)
	case "open-url":
		// What BROWSER and the xdg-open shim run in a child of the agent (internal).
		os.Exit(openurl.RunHelper(args, os.Getenv, os.Stderr))
	case "store-version":
		fmt.Println(storeversion.Supported)
	case "version", "--version", "-v":
		fmt.Printf("outpost-host %s (%s/%s, protocol %d)\n", version, runtime.GOOS, runtime.GOARCH, wire.Protocol)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "outpost-host: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "outpost-host:", err)
		os.Exit(1)
	}
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return ""
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

func userAgent() string { return "outpost-host/" + version }

// controlPlaneIssuer asks the control plane which OpenID Connect issuer it trusts
// (GET /api/v1/config). It returns "" when the control plane cannot say.
func controlPlaneIssuer(ctx context.Context, controlPlane string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(controlPlane, "/")+"/api/v1/config", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", userAgent())
	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var cfg struct {
		Issuer string `json:"issuer"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&cfg) != nil {
		return ""
	}
	return cfg.Issuer
}

// enrolment is what this machine was enrolled against before the command ran.
type enrolment struct{ ControlPlane, Issuer string }

// issuer chooses the identity provider for an enrolment. A new enrolment, or one moving to
// another control plane, takes the one that control plane names. An existing one keeps its
// own: the issuer decides who owns this machine, so the control plane cannot move it. Only
// the flag or $OUTPOST_ISSUER (explicit) does.
func (was enrolment) issuer(explicit, named, controlPlane string) string {
	if explicit != "" {
		return pick(explicit)
	}
	if was.Issuer != "" && was.ControlPlane == controlPlane {
		return was.Issuer
	}
	return pick(named, was.Issuer, config.DefaultIssuer)
}

func cmdEnrol(args []string) error {
	fs := flag.NewFlagSet("enrol", flag.ExitOnError)
	controlPlane := fs.String("control-plane", "", "control plane URL (default $OUTPOST_CONTROL_PLANE or "+config.DefaultControlPlane+")")
	issuer := fs.String("issuer", "", "OIDC issuer (default $OUTPOST_ISSUER or "+config.DefaultIssuer+")")
	clientID := fs.String("client-id", config.DefaultClientID, "OAuth client id")
	store := fs.String("store", "auto", "where the refresh token goes: auto, keychain or file")
	force := fs.Bool("force", false, "sign in again even when the stored sign-in still works")
	name := fs.String("name", "", "what to call this machine in your list (default: its hostname)")
	noName := fs.Bool("no-name", false, "do not send a name: the server only ever sees the device id")
	_ = fs.Parse(args)

	dir, err := config.Dir()
	if err != nil {
		return err
	}
	dev, err := config.LoadDevice(dir)
	if err != nil && !errors.Is(err, config.ErrNotEnrolled) {
		return err
	}
	if dev == nil {
		dev = &config.Device{DeviceID: wire.NewUUID()}
	}
	was := enrolment{ControlPlane: dev.ControlPlane, Issuer: dev.Issuer}
	dev.ControlPlane = pick(*controlPlane, os.Getenv("OUTPOST_CONTROL_PLANE"), dev.ControlPlane, config.DefaultControlPlane)
	dev.ClientID = *clientID
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	explicit, named := pick(*issuer, os.Getenv("OUTPOST_ISSUER")), controlPlaneIssuer(ctx, dev.ControlPlane)
	dev.Issuer = was.issuer(explicit, named, dev.ControlPlane)
	if explicit == "" && named != "" && pick(named) != dev.Issuer {
		fmt.Printf("note: %s names a different identity provider (%s); this machine keeps %s.\n      To move it, run: outpost-host enrol --issuer %s\n",
			dev.ControlPlane, named, dev.Issuer, named)
	}
	ep := enrol.Discover(ctx, httpClient, dev.Issuer)

	var tokens *enrol.Tokens
	var st config.Store
	// The stored sign-in goes only to the identity provider that issued it.
	if !*force && dev.CredentialStore != "" && dev.Issuer == was.Issuer {
		// Already signed in: reuse the stored sign-in when it still works.
		if s, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID); err == nil {
			if refresh, err := s.Get(); err == nil {
				if t, err := enrol.Refresh(ctx, httpClient, ep, dev.ClientID, refresh); err == nil {
					tokens, st = t, s
					if t.RefreshToken != "" {
						_ = s.Set(t.RefreshToken)
					}
					fmt.Println("Already signed in; registering again.")
				}
			}
		}
	}
	if tokens == nil {
		st, err = config.ChooseStore(dir, *store, dev.DeviceID)
		if err != nil {
			return err
		}
		flow := &enrol.Flow{Client: httpClient, Endpoint: ep, ClientID: dev.ClientID, Scope: config.DefaultScope}
		da, err := flow.Start(ctx)
		if err != nil {
			return err
		}
		link := da.VerificationURIComplete
		if link == "" {
			link = da.VerificationURI
		}
		fmt.Printf("\nTo enrol this machine, open:\n\n    %s\n\nand confirm the code:\n\n    %s\n\nWaiting for approval…\n", link, da.UserCode)
		tokens, err = flow.Poll(ctx, da)
		if err != nil {
			return err
		}
		if err := st.Set(tokens.RefreshToken); err != nil {
			return fmt.Errorf("storing the refresh token (%s): %w", st.Kind(), err)
		}
		dev.CredentialStore = st.Kind()
		dev.EnrolledAt = time.Now().UTC()
	}
	if err := config.SaveDevice(dir, dev); err != nil {
		return err
	}
	// A new enrolment starts from the control plane's next directory, never an older one.
	if err := peer.WipeDirectory(dir); err != nil {
		return err
	}
	fmt.Printf("Signed in. Device %s; refresh token in the %s store.\n", dev.DeviceID, dev.CredentialStore)

	label := pick(*name, hostenv.Host().Hostname)
	if *noName {
		label = ""
	}
	reg, err := enrol.Register(ctx, httpClient, dev.ControlPlane, tokens.AccessToken, enrol.Registration{
		DeviceID: dev.DeviceID, Name: label, OS: runtime.GOOS, Arch: runtime.GOARCH, AgentVersion: version,
	})
	var refused *enrol.RefusedError
	switch {
	case errors.As(err, &refused):
		fmt.Printf("Outpost did not add this machine: %s\n", refused.Message)
		return errors.New("registration with the control plane was refused")
	case errors.Is(err, enrol.ErrNotSupported):
		fmt.Printf("warning: %s (%s); the local enrolment is kept and the agent can still connect.\n", err, dev.ControlPlane)
	case err != nil:
		fmt.Printf("warning: %v\nThe local enrolment is kept; run `outpost-host enrol` again to retry the registration.\n", err)
		return errors.New("registration with the control plane failed")
	default:
		dev.Registered, dev.Name = true, reg.Name
		if err := config.SaveDevice(dir, dev); err != nil {
			return err
		}
		fmt.Printf("Registered with %s as %q.\n", dev.ControlPlane, reg.Name)
	}
	if os.Getenv("OUTPOST_INSTALLER") == "" {
		fmt.Println("Next: outpost-host install   (or outpost-host run to try it in the foreground)")
	}
	return nil
}

func connectURL(controlPlane string) (string, error) {
	u, err := url.Parse(controlPlane)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	case "wss", "ws":
	default:
		return "", fmt.Errorf("control plane URL must be https or http: %s", controlPlane)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/hosts/connect"
	return u.String(), nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// stablePromptURL names the deployment a host socket belongs to, by the address of its shared
// agent prompt (including any reverse-proxy path prefix; a custom dev hub uses its origin). The
// prompt itself is compiled in: the address only tells the hosted service from another
// deployment.
func stablePromptURL(target string) (string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("invalid host socket URL scheme %q", u.Scheme)
	}
	prefix, standard := strings.CutSuffix(u.Path, "/api/v1/hosts/connect")
	if !standard {
		prefix = ""
	}
	u.Path = prefix + "/api/v1/agents/stable-prompt"
	u.RawPath, u.RawQuery, u.Fragment = "", "", ""
	return u.String(), nil
}

func cmdConfig(args []string) error {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	enabled := fs.Bool("wire-log", false, "save raw session CLI messages on this machine")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NFlag() == 0 || fs.NArg() != 0 {
		return errors.New("usage: outpost-host config --wire-log=true|false")
	}
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	if err := config.SetWireLog(dir, *enabled); err != nil {
		return err
	}
	fmt.Printf("Saved wireLog=%t in %s\n", *enabled, filepath.Join(dir, config.SettingsFile))
	return nil
}

// envFlags collects repeated --env NAME=VALUE.
type envFlags []string

func (e *envFlags) String() string { return strings.Join(*e, " ") }

func (e *envFlags) Set(v string) error {
	if name, _, ok := strings.Cut(v, "="); !ok || name == "" {
		return fmt.Errorf("%q is not NAME=VALUE", v)
	}
	*e = append(*e, v)
	return nil
}

// flagSet reports whether name was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// logTo sends the log, and the report of a crash, to the end of path.
func logTo(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	log.SetOutput(f)
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	controlPlane := fs.String("control-plane", "", "control plane URL (default: the enrolment's)")
	hub := fs.String("hub", "", "connect to this ws(s) URL instead (a dev hub)")
	insecure := fs.Bool("insecure-no-auth", false, "no bearer token (only with --hub ws://<loopback>)")
	noLoginEnv := fs.Bool("no-login-env", false, "do not capture the login shell's environment for children")
	noOpenURL := fs.Bool("no-open-url", false, "do not catch the URLs children open (BROWSER, xdg-open) as login links")
	noUpdate := fs.Bool("no-update", false, "do not update this agent automatically (also OUTPOST_UPDATE=off)")
	wireLog := fs.Bool("wire-log", os.Getenv("OUTPOST_WIRE_LOG") == "1", "save raw session CLI messages in the local state directory (also OUTPOST_WIRE_LOG=1)")
	terminalIdle := fs.Duration("terminal-idle", process.DefaultTerminalIdle, "close a terminal after this long without input or output (0: never)")
	// What a service manager that cannot set the environment or catch the output (Windows' Task
	// Scheduler) passes instead.
	var setEnv envFlags
	fs.Var(&setEnv, "env", "set NAME=VALUE in the agent's environment before anything else (repeatable)")
	logFile := fs.String("log-file", "", "append the log to this file instead of standard error")
	_ = fs.Parse(args)
	for _, kv := range setEnv {
		name, value, _ := strings.Cut(kv, "=")
		_ = os.Setenv(name, value)
	}
	if !flagSet(fs, "wire-log") {
		*wireLog = os.Getenv("OUTPOST_WIRE_LOG") == "1"
	}
	if *logFile != "" {
		if err := logTo(*logFile); err != nil {
			return err
		}
	}
	// A restart on Windows is a new process: let the old one go first.
	awaitPredecessor()
	idle := *terminalIdle
	if idle <= 0 {
		idle = -1 // never
	}

	dir, err := config.Dir()
	if err != nil {
		return err
	}
	// One agent for a state directory, ever: a second one refuses to start.
	release, err := claimInstance(dir, instanceHandover)
	if err != nil {
		return err
	}
	defer release()
	bin, binErr := binaryPath()
	// A version that was just installed is on probation: before anything that could fail, count
	// this start, and go back to the previous binary if it keeps failing (AGENTS.md "Releases").
	guard := &update.Guard{StateDir: dir, Binary: bin, Current: version, Logf: log.Printf}
	if binErr == nil && guard.Start() {
		return restartInto(bin)
	}
	// The agent once it exists, so a rollback can stop what it started first.
	var started atomic.Pointer[agent.Agent]
	if guard.Watching() {
		// Armed before anything that could hang, so a start that never gets as far as
		// connecting is caught too. A rollback replaces this process with the binary put back.
		window := update.DefaultHealthWindow
		if d, err := time.ParseDuration(os.Getenv("OUTPOST_UPDATE_HEALTH_WINDOW")); err == nil && d > 0 {
			window = d // tests
		}
		t := time.AfterFunc(window, func() {
			if guard.Fail(fmt.Sprintf("%s did not connect within %s of starting", version, window)) {
				if a := started.Load(); a != nil {
					a.Shutdown(5 * time.Second)
				}
				log.Fatal(restartInto(bin))
			}
		})
		defer t.Stop()
	}
	dev, devErr := config.LoadDevice(dir)
	var target string
	var tokens conn.TokenSource
	// The server whose releases this agent follows. A dev hub is not one.
	var updateFrom string
	switch {
	case *insecure:
		u, err := url.Parse(*hub)
		if *hub == "" || err != nil || u.Scheme != "ws" || !isLoopback(u.Hostname()) {
			return errors.New("--insecure-no-auth is only honoured with --hub ws://127.0.0.1:PORT/… (plain ws on loopback)")
		}
		target = *hub
		if dev == nil {
			id, err := devDeviceID(dir)
			if err != nil {
				return err
			}
			dev = &config.Device{DeviceID: id}
		}
		log.Printf("dev mode: no authentication, hub %s", target)
	default:
		if devErr != nil {
			return devErr
		}
		ts, err := deviceTokens(dir, dev)
		if err != nil {
			return err
		}
		tokens = ts
		target = *hub
		if target == "" {
			updateFrom = pick(*controlPlane, os.Getenv("OUTPOST_CONTROL_PLANE"), dev.ControlPlane, config.DefaultControlPlane)
			if target, err = connectURL(updateFrom); err != nil {
				return err
			}
		}
	}

	login := &hostenv.Login{Disabled: *noLoginEnv}
	openURLDir := ""
	if !*noOpenURL && binErr == nil {
		// Under this agent's own state directory, so two agents for the same person (the
		// installed one and one under test, or two installs) never share a socket: the second
		// to start would take the first one's sign-in links away.
		openURLDir = filepath.Join(dir, "open-url")
	}
	promptURL, err := stablePromptURL(target)
	if err != nil {
		return err
	}
	mcpURL := os.Getenv("OUTPOST_MCP_URL")
	if mcpURL == "" && (promptURL == config.DefaultControlPlane+"/api/v1/agents/stable-prompt" ||
		promptURL == config.LegacyControlPlane+"/api/v1/agents/stable-prompt") {
		mcpURL = "https://mcp.agentoutpost.app/mcp"
	}
	// The account this machine signed in as.
	var owner string
	var verifier peer.Verifier
	if tokens != nil {
		// A browser is trusted when its owner proves, with a token from the identity provider,
		// that they are the account this machine signed in as. The account comes from this
		// machine's own sign-in; the control plane has no say in it.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		token, _, err := tokens.Token(ctx)
		cancel()
		if err != nil {
			return err
		}
		if owner = enrol.Subject(token); owner == "" {
			return errors.New("the sign-in token names no account: run `outpost-host enrol --force`")
		}
		issuer := pick(os.Getenv("OUTPOST_ISSUER"), dev.Issuer, config.DefaultIssuer)
		verifier = peer.NewOIDCVerifier(context.Background(), issuer, pick(os.Getenv("OUTPOST_WEB_CLIENT_ID"), config.DefaultWebClientID))
	} else {
		// Dev mode has no identity provider: the dev server's single account owns everything.
		owner, verifier = "dev", peer.DevVerifier{}
	}
	// The account's other machines, as the control plane's directory lists them, and its
	// switches.
	directory := &peer.Directory{Dir: dir, Owner: owner, DeviceID: dev.DeviceID}
	if err := directory.Load(); err != nil {
		log.Printf("reading the machine directory: %v", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// On Windows, ending the service's task must end the agent too.
	watchServiceHost(cancel)
	// outpost-local listens before the agent starts, so sessions it recovers get it too.
	local := listenLocalMCP(dir, binErr, dev.DeviceID, pick(updateFrom, target), directory)
	a := agent.New(agent.Options{MCPURL: mcpURL, DeviceID: dev.DeviceID, Version: version, Env: login.Env, RefreshEnv: login.Refresh, DetectTools: true, StateDir: dir,
		TerminalIdle: idle, OpenURLDir: openURLDir, Binary: bin, WireLog: *wireLog, LocalMCP: local.launcher(bin), PublicMCP: local.publicMCP(directory), AgentMigration: directory.AgentMigrationEnabled})
	var updated atomic.Bool
	if updateFrom == "" {
		updateFrom = pick(os.Getenv("OUTPOST_CONTROL_PLANE"))
	}
	first := update.DefaultFirst
	if d, err := time.ParseDuration(os.Getenv("OUTPOST_UPDATE_FIRST")); err == nil {
		first = d // tests
	}
	updates := &hostUpdates{
		ctx:       ctx,
		automatic: autoUpdater(dir, bin, binErr, updateFrom, *noUpdate, dev.DeviceID, tokens),
		loop:      update.Loop{First: first, Busy: func() update.Hold { return sessionsBusy(a) }},
		restart:   func() { updated.Store(true); cancel() },
		newManual: func() (*update.Updater, error) {
			if binErr != nil {
				return nil, binErr
			}
			src, err := update.FromEnv(os.Getenv, pick(updateFrom, config.DefaultControlPlane), dir, userAgent())
			if err != nil {
				return nil, err
			}
			identify(src, dev.DeviceID, tokens)
			return &update.Updater{Current: version, Source: src, Binary: bin, StateDir: dir, Retry: true, Logf: log.Printf}, nil
		},
	}
	updates.register(a.Router)
	updates.start()
	started.Store(a)
	status := config.Status{PID: os.Getpid(), URL: target, Version: version}
	// The agent's methods are served to paired clients over their encrypted channels. The
	// control plane's socket gets no router: it can relay to this machine, not run things on it.
	store := &peer.Store{Dir: dir}
	static, err := store.Identity()
	if err != nil {
		return err
	}
	peers := &peer.Table{MCPURL: mcpURL, HostID: dev.DeviceID, Static: static, Store: store, Router: a.Router,
		Info: a.Hello, Logf: log.Printf}
	peers.Owner, peers.Verifier = owner, verifier
	// Machine-to-machine channels: siblings from the directory, and their channels closed when
	// their level or key changes.
	peers.Directory = directory
	directory.Changed = peers.SiblingsChanged
	// Keys trusted under another account do not carry over to this one.
	if dropped, err := peers.Store.BindOwner(owner); err != nil {
		return err
	} else if dropped > 0 {
		log.Printf("this machine is enrolled to a different account than before: forgot %d trusted keys", dropped)
	}
	// The owner's other machines count only as far as a trusted browser vouched for them.
	directory.SetTrusted(peers.Store.Machines())
	var wake func(context.Context, string) error
	var timers func(context.Context) (map[string]time.Time, error)
	var watchLifecycle func(context.Context, func(wire.HostLifecycleParams))
	if a.Sessions2 != nil {
		wake = a.Sessions2.DeliverWake
		timers = a.Sessions2.PendingTimers
		watchLifecycle = a.Sessions2.WatchLifecycle
		a.Sessions2.CanWake = peer.CanWake(store, directory)
		a.Sessions2.ScheduleAuthority = peer.ScheduleAuthority(store, directory)
	}
	client := conn.New(conn.Config{Wake: wake, Timers: timers, WatchLifecycle: watchLifecycle, Directory: directory,
		// The control plane asks on every connection: proving the key lets it list this
		// machine to the account's others under a key it knows is this machine's.
		Prove: func(p wire.HostProveParams) (*wire.HostProveResult, error) {
			return peer.Prove(static, dev.DeviceID, peers.Owner, p)
		},
		URL: target, DeviceID: dev.DeviceID, Tokens: tokens, Peers: peers, Hello: a.SafeHello, UserAgent: userAgent(),
		// The machine's public key, so browsers can open a channel to it. They pin it on first
		// use; the control plane could lie about it once, and never unnoticed after that.
		Announce: func(notify func(string, any) error) {
			_ = notify(wire.MethodHostKey, map[string]string{"publicKey": hex.EncodeToString(static.Public)})
		},
		Fatal: func(err error) bool { return errors.Is(err, enrol.ErrRevoked) || errors.Is(err, config.ErrNoToken) },
		Logf:  log.Printf,
		OnState: func(state string, err error) {
			status.State, status.Since = state, time.Now().UTC()
			if state == conn.StateConnected {
				guard.Healthy()
				status.Connects++
				status.ConnectedAt = status.Since
				status.LastError = ""
			}
			if err != nil {
				status.LastError = err.Error()
			}
			_ = config.SaveStatus(dir, status)
		},
	})
	if a.Sessions2 != nil {
		a.Sessions2.ChangeWake = client.ChangeWake
		a.Sessions2.StartScheduleTimers()
		a.Sessions2.Notify = notifyOwner(a, peers, client)
		a.Sessions2.NotifyQuestion = notifyOwnerQuestion(a, peers, client)
		if d := peers.Directory; d != nil {
			a.Sessions2.Questions = d.InboxEnabled
			a.Sessions2.RetryStart = d.StartRetryEnabled
		}
	}
	if d := peers.Directory; d != nil && a.Tools != nil {
		a.Tools.Allowed = d.CLIAutoUpdateEnabled
		go a.Tools.RunAuto(ctx)
	}
	local.serve(ctx, a, peers, owner, client)
	// A client on this computer (the desktop app) reaches the agent over a socket of the user's
	// own, not through the relay. status.json says where it is and which key the agent answers
	// with, so the app need not take the relay's word for the key.
	if ln, err := usersock.Listen(usersock.Path(dir, "client")); err != nil {
		log.Printf("clients on this computer cannot connect directly: %v", err)
	} else {
		status.ClientSocket, status.HostKey = usersock.Path(dir, "client"), hex.EncodeToString(static.Public)
		go peers.ServeLocal(ctx, ln)
		log.Printf("clients on this computer connect at %s", status.ClientSocket)
	}
	a.SetGitHubToken(client.GitHubToken)
	// Login links carry sign-in URLs, so they go to paired clients, never to the control plane.
	a.SetNotifier(func(method string, params any) error { return peers.Notify(peer.ScopeSteer, method, params) })
	log.Printf("outpost-host %s: device %s, connecting to %s", version, dev.DeviceID, target)
	var refreshDone chan struct{}
	if a.Sessions2 != nil {
		refreshDone = make(chan struct{})
		go func() {
			defer close(refreshDone)
			a.Sessions2.RefreshPullRequests(ctx, func(ctx context.Context) (string, error) { return client.GitHubToken(ctx, "") })
		}()
	}
	err = client.Run(ctx)
	cancel()
	if refreshDone != nil {
		<-refreshDone
	}
	log.Printf("stopping: ending child processes")
	a.Shutdown(5 * time.Second)
	if updated.Load() {
		return restartInto(bin)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return nil
	case errors.Is(err, conn.ErrRevoked), errors.Is(err, conn.ErrReplaced), errors.Is(err, enrol.ErrRevoked), errors.Is(err, config.ErrNoToken):
		// A deliberate stop: exit 0 so the service manager does not restart into the same answer.
		log.Printf("stopped: %v", err)
		if tokens != nil {
			forgetRemovedSignIn(dir, dev, conn.RemovedSignIn(err), revokeSignIn)
		}
		return nil
	}
	return err
}

// forgetRemovedSignIn acts on what the control plane said of a removed machine's sign-in, as
// `outpost-host unenrol` does: revoke it when it was this machine's alone, then forget it and
// the enrolment, keeping the machine's own key. When it is shared with another of the account's
// machines it is forgotten without being revoked, which would sign that machine out too. When
// the control plane said nothing of it (an older server, or a 403 from something in front of
// it), nothing is touched.
func forgetRemovedSignIn(dir string, dev *config.Device, signIn conn.SignIn, revoke func(*config.Device, string) error) {
	if signIn == conn.SignInUnsaid || dev == nil {
		return
	}
	if signIn == conn.SignInEnded {
		if st, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID); err == nil {
			if refresh, err := st.Get(); err == nil {
				if err := revoke(dev, refresh); err != nil {
					// The relay ends the session too; this is the machine's own half.
					log.Printf("removed from the account: revoking the sign-in failed: %v", err)
				}
			}
		}
	}
	if err := forgetLocalSignIn(dir, dev); err != nil {
		log.Printf("removed from the account: forgetting the sign-in failed: %v", err)
		return
	}
	if signIn == conn.SignInEnded {
		log.Printf("removed from the account: signed out; run `outpost-host enrol` to add this machine again")
	} else {
		log.Printf("removed from the account: forgot the sign-in, which another machine shares; run `outpost-host enrol` to add this machine again")
	}
}

// revokeSignIn revokes a refresh token at the identity provider (Keycloak's offline session).
func revokeSignIn(dev *config.Device, refresh string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return enrol.Revoke(ctx, httpClient, enrol.Discover(ctx, httpClient, dev.Issuer), dev.ClientID, refresh)
}

// localMCP is outpost-local, the on-device MCP server for this machine's sessions (nil when
// its socket could not be opened: they keep today's configuration).
type localMCP struct{ srv *localmcp.Server }

// listenLocalMCP opens outpost-local's socket. It serves once the agent is up (serve); callers
// that connect sooner wait in the socket's queue. Sessions get it while the server's switch
// (localMcp) is on.
func listenLocalMCP(dir string, binErr error, deviceID, webURL string, directory *peer.Directory) *localMCP {
	if binErr != nil {
		return nil
	}
	featureOn := func(name string) bool {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("OUTPOST_FEATURE_" + name))) {
		case "1", "true", "on", "yes":
			return true
		}
		return false
	}
	srv := &localmcp.Server{DeviceID: deviceID, WebURL: webOrigin(webURL), Version: version, Logf: log.Printf, Grok: featureOn("GROK"),
		Enabled: func() bool {
			on, _ := directory.Switches()
			return on
		}}
	if err := srv.Listen(localmcp.SocketPath(dir)); err != nil {
		log.Printf("outpost-local is off: %v", err)
		return nil
	}
	return &localMCP{srv}
}

// launcher is what a session's harness adds, or nil while it is off.
func (l *localMCP) launcher(bin string) func() []string {
	if l == nil {
		return nil
	}
	return func() []string { return l.srv.Launch(bin) }
}

// publicMCP: named agents keep the public Outpost entry unless outpost-local serves and
// reaches the account's other machines (both server switches on); then outpost-local alone.
func (l *localMCP) publicMCP(directory *peer.Directory) func() bool {
	return func() bool {
		if l == nil {
			return true
		}
		local, siblings := directory.Switches()
		return !local || !siblings
	}
}

func (l *localMCP) serve(ctx context.Context, a *agent.Agent, peers *peer.Table, owner string, relay *conn.Client) {
	if l == nil {
		return
	}
	l.srv.Router, l.srv.Hello, l.srv.Spawns = a.Router, a.Hello, a.OpenURL
	l.srv.Directory, l.srv.Owner = peers.Directory, owner
	if d := peers.Directory; d != nil {
		l.srv.SessionReply = d.SessionReplyEnabled
	}
	l.srv.ReplyStall = replyStall()
	l.srv.GitHub = relay.GitHubList
	l.srv.Groups = relay.Groups
	if a.Sessions2 != nil {
		l.srv.Handoff = a.Sessions2.Handoff
	}
	l.srv.NotifyOperator = notifyOwner(a, peers, relay)
	l.srv.NotifyInbox = notifyOwnerInbox(a, peers, relay)
	l.srv.Dialer = func(ctx context.Context, id, sessionID string) (mcptools.Conn, error) {
		c, err := peers.DialSibling(ctx, id)
		if err != nil {
			return nil, err
		}
		// The session is this machine's own attribution of the process that asked.
		return c.For(sessionID), nil
	}
	go l.srv.Serve(ctx)
	log.Printf("outpost-local listening on %s", l.srv.Path())
}

// replyStall is OUTPOST_SESSION_REPLY_STALL (a Go duration such as 45m): how long a session
// started with reply may show no progress before its caller is told it has stalled. Unset or
// invalid, outpost-local's default applies.
func replyStall() time.Duration {
	v := strings.TrimSpace(os.Getenv("OUTPOST_SESSION_REPLY_STALL"))
	if v == "" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Minute {
		log.Printf("OUTPOST_SESSION_REPLY_STALL=%q is not a duration of a minute or more; using the default", v)
		return 0
	}
	return d
}

// notifyOwner tells the owner about a session: an agent's notify_operator, or a reminder going
// off. Their own clients first, over their encrypted channels: the relay cannot write into
// those, and it waits for a client in use to say it showed this. Nobody connected is no
// failure; the relay then alerts the phone.
func notifyOwner(a *agent.Agent, peers *peer.Table, relay *conn.Client) func(context.Context, wire.HostNotifyOperatorParams) error {
	deliver := notifyOwnerInbox(a, peers, relay)
	return func(ctx context.Context, p wire.HostNotifyOperatorParams) error {
		return deliver(ctx, p, nil, nil)
	}
}

func notifyOwnerInbox(a *agent.Agent, peers *peer.Table, relay *conn.Client) func(context.Context, wire.HostNotifyOperatorParams, *string, *string) error {
	deliver := notifyOwnerNote(a, peers, relay)
	return func(ctx context.Context, p wire.HostNotifyOperatorParams, title, body *string) error {
		return deliver(ctx, p, title, body, nil)
	}
}

// notifyOwnerQuestion alerts the owner to a question a named agent filed, as a steer note is:
// their own clients, then the relay for the phone. Until the apps draw a question as a card of
// its own, the note it leaves in Inbox is where the person reads it.
func notifyOwnerQuestion(a *agent.Agent, peers *peer.Table, relay *conn.Client) func(context.Context, session.QuestionAlert) error {
	deliver := notifyOwnerNote(a, peers, relay)
	return func(ctx context.Context, q session.QuestionAlert) error {
		p := wire.HostNotifyOperatorParams{SessionID: &q.SessionID, Message: wire.Opt(q.Message), Kind: wire.Ptr(wire.NoticeKindSteer)}
		return deliver(ctx, p, &q.Title, &q.Body, &q.QuestionID)
	}
}

// notifyOwnerNote is notifyOwnerInbox, and for a question names it in the notice.
func notifyOwnerNote(a *agent.Agent, peers *peer.Table, relay *conn.Client) func(context.Context, wire.HostNotifyOperatorParams, *string, *string, *string) error {
	return func(ctx context.Context, p wire.HostNotifyOperatorParams, title, body, questionID *string) error {
		if p.Message == nil && p.Reason == nil && questionID == nil && p.SessionID != nil && a.Sessions2 != nil {
			p.RequestID = a.Sessions2.PendingPushRequest(ctx, *p.SessionID)
		}
		// Who it is from, for the phone's title and picture. The relay is sent it only when it
		// asked (conn.Client.NotifyOperator); the app's own clients know the session already.
		if p.SessionID != nil && a.Sessions2 != nil {
			if name, icon := a.Sessions2.PushSender(ctx, *p.SessionID); name != "" {
				p.AgentName, p.AgentIconURL = &name, wire.Opt(icon)
			}
		}
		kind := wire.NoticeKindSteer
		if p.Kind != nil {
			kind = *p.Kind
		}
		id := wire.NewUUID()
		if questionID != nil {
			// The note stands for the question: kept under its id, and removed with it. An
			// alert that comes again (a snooze ended, or its time to ask again) replaces it.
			id = *questionID
			if a.Sessions2 != nil {
				_ = a.Sessions2.UpdateInboxNote(ctx, id, wire.InboxNoteActionDismiss)
			}
		}
		now := time.Now().UTC()
		persisted := false
		if a.Sessions2 != nil {
			noteBody := ""
			switch {
			case body != nil && *body != "":
				noteBody = *body
			case p.Message != nil && *p.Message != "":
				noteBody = *p.Message
			case p.Reason != nil && *p.Reason == wire.NoticeReasonReminder:
				noteBody = "Reminder"
			case kind == wire.NoticeKindSteer:
				noteBody = "Needs your attention"
			default:
				noteBody = "Sent you a note"
			}
			_, err := a.Sessions2.RecordInboxNote(ctx, session.InboxNote{
				ID:        id,
				SessionID: wire.Val(p.SessionID, ""),
				Kind:      string(kind),
				Title:     wire.Val(title, ""),
				Body:      noteBody,
				RequestID: wire.Val(p.RequestID, ""),
				Reason:    string(wire.Val(p.Reason, "")),
				CreatedAt: now,
			})
			if err == nil {
				persisted = true
			} else {
				log.Printf("inbox: persisting note: %v", err)
			}
		}
		// Only the short lock-screen-safe message goes over operator.notice and to the relay;
		// title and rich markdown body stay on this machine in inbox_notes.
		_ = peers.Notify(peer.ScopeView, wire.MethodOperatorNotice, wire.OperatorNoticeParams{
			ID: id, SessionID: p.SessionID, Kind: kind, Message: p.Message, Reason: p.Reason, RequestID: p.RequestID, QuestionID: questionID, At: wire.Time(now),
		})
		if err := relay.NotifyOperator(ctx, p); err != nil {
			// When the note is already persisted in Inbox, no registered phone or open browser
			// right now is not a delivery failure.
			var we *wire.Error
			if persisted && errors.As(err, &we) && we.Code == wire.CodeNotFound {
				return nil
			}
			return err
		}
		return nil
	}
}

// webOrigin is the web app's origin for a control plane or socket URL.
func webOrigin(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	return u.Scheme + "://" + u.Host
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	socket := fs.String("socket", "", "the running agent's outpost-local socket (default: this user's)")
	_ = fs.Parse(args)
	path := *socket
	if path == "" {
		dir, err := config.Dir()
		if err != nil {
			return err
		}
		path = localmcp.SocketPath(dir)
	}
	return localmcp.Bridge(path, os.Stdin, os.Stdout)
}

// deviceTokens is the source of this machine's host access tokens, from its enrolment.
func deviceTokens(dir string, dev *config.Device) (*enrol.TokenSource, error) {
	store, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID)
	if err != nil {
		return nil, err
	}
	ts := &enrol.TokenSource{Client: httpClient, ClientID: dev.ClientID, Store: store}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	ts.Endpoint = enrol.Discover(ctx, httpClient, pick(os.Getenv("OUTPOST_ISSUER"), dev.Issuer, config.DefaultIssuer))
	cancel()
	return ts, nil
}

// identify lets a server source say which machine is asking, so the server can offer the
// release pinned to it.
func identify(src update.Source, deviceID string, tokens conn.TokenSource) {
	if ss, ok := src.(*update.ServerSource); ok && tokens != nil && deviceID != "" {
		ss.DeviceID = deviceID
		ss.Token = func(ctx context.Context) (string, error) {
			token, _, err := tokens.Token(ctx)
			return token, err
		}
	}
}

// autoUpdater is the updater the running agent uses, or nil when this agent does not update
// itself. Why not is logged and shown by `outpost-host status`.
func autoUpdater(dir, bin string, binErr error, controlPlane string, off bool, deviceID string, tokens conn.TokenSource) *update.Updater {
	reason := update.Disabled(version, off, os.Getenv)
	var src update.Source
	if reason == "" && binErr != nil {
		reason = "cannot find this binary: " + binErr.Error()
	}
	if reason == "" {
		var err error
		if src, err = update.FromEnv(os.Getenv, controlPlane, dir, userAgent()); err != nil {
			reason = err.Error()
		}
		// The server offers this machine the release pinned to it, if there is one.
		identify(src, deviceID, tokens)
	}
	// A fresh state for this run, keeping what an update or a rollback left for status and probation.
	fresh := func(prev *update.State) update.State {
		st := update.State{Current: version, Pending: prev.Pending, RolledBack: prev.RolledBack, RolledBackTo: prev.RolledBackTo,
			RolledBackAt: prev.RolledBackAt, RollbackReason: prev.RollbackReason}
		if prev.Latest == version {
			st.UpdatedAt, st.UpdatedFrom = prev.UpdatedAt, prev.UpdatedFrom
		}
		return st
	}
	if reason != "" {
		log.Printf("update: off: %s", reason)
		_ = update.ChangeState(dir, func(s *update.State) {
			*s = fresh(s)
			s.Result, s.Reason = update.ResultOff, reason
		})
		return nil
	}
	log.Printf("update: following the %s source", src.Name())
	_ = update.ChangeState(dir, func(s *update.State) {
		*s = fresh(s)
		s.Source, s.Result = src.Name(), update.ResultCurrent
	})
	return &update.Updater{Current: version, Source: src, Binary: bin, StateDir: dir, Logf: log.Printf}
}

// sessionsBusy says what restarting the agent now would cut short. When the record cannot be
// read it counts as a running turn: the update waits, but no longer than for a turn.
func sessionsBusy(a *agent.Agent) update.Hold {
	if a.Sessions2 == nil {
		return update.Hold{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	busy, err := a.Sessions2.Busy(ctx)
	if err != nil {
		log.Printf("update: reading the sessions: %v", err)
		return update.Hold{Turns: 1}
	}
	return hold(busy)
}

func hold(a session.Activity) update.Hold {
	return update.Hold{Turns: a.Turns, NeedYou: a.NeedYou, Background: a.Background}
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	check := fs.Bool("check", false, "only say whether a newer release exists")
	noRestart := fs.Bool("no-restart", false, "replace the binary but leave the running service alone")
	rollback := fs.Bool("rollback", false, "put back the binary the last update replaced (needs no network)")
	force := fs.Bool("force", false, "restart at once, even mid-turn or while a session waits on you (its pending request is lost)")
	wait := fs.Duration("wait", defaultUpdateWait, "how long to wait for running turns and background tasks to finish before giving up")
	_ = fs.Parse(args)
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// One budget for the whole command: the wait before the binary changes and the recheck
	// just before the restart share it.
	var deadline time.Time
	restartAllowed := func() error {
		if deadline.IsZero() {
			deadline = time.Now().Add(max(*wait, 0))
		}
		return awaitRestart(ctx, dir, *noRestart, *force, deadline, *wait)
	}
	if *rollback && *check {
		return errors.New("--rollback changes the binary: it does not go with --check")
	}
	if *rollback {
		bin, err := binaryPath()
		if err != nil {
			return err
		}
		if err := restartAllowed(); err != nil {
			return fmt.Errorf("%w. Nothing was changed", err)
		}
		if d := runningAgent(dir); d != nil && update.Newer(version, d.Version) {
			// Already put back, and the restart was held off: only the restart is left.
			fmt.Printf("%s is already back at %s; the service still runs %s.\n", version, bin, d.Version)
			return restartService(*noRestart, "the previous binary")
		}
		rctx, rcancel := context.WithTimeout(ctx, time.Minute)
		defer rcancel()
		back, err := update.Rollback(rctx, dir, bin, version, "rolled back by hand (outpost-host update --rollback)", nil)
		if err != nil {
			return err
		}
		fmt.Printf("Put %s back at %s. Updates skip %s from now on; `outpost-host update` installs it again.\n", back, bin, version)
		if err := restartAllowed(); err != nil {
			return fmt.Errorf("%w. The service runs %s until it next restarts", err, back)
		}
		return restartService(*noRestart, "the previous binary")
	}
	controlPlane := os.Getenv("OUTPOST_CONTROL_PLANE")
	dev, devErr := config.LoadDevice(dir)
	if devErr == nil {
		controlPlane = pick(controlPlane, dev.ControlPlane)
	}
	src, err := update.FromEnv(os.Getenv, pick(controlPlane, config.DefaultControlPlane), dir, userAgent())
	if err != nil {
		return err
	}
	if devErr == nil {
		// As the service does, so a machine pinned to a release is offered that one here too.
		if ts, err := deviceTokens(dir, dev); err == nil {
			identify(src, dev.DeviceID, ts)
		}
	}
	bin, err := binaryPath()
	if err != nil {
		return err
	}
	// A person asking installs even a version that was rolled back here.
	u := &update.Updater{Current: version, Source: src, Binary: bin, StateDir: dir, Retry: true}
	cctx, ccancel := context.WithTimeout(ctx, time.Minute)
	rel, newer, err := u.Check(cctx)
	ccancel()
	if err != nil {
		return fmt.Errorf("checking the %s source: %w", src.Name(), err)
	}
	fmt.Printf("running %s; the %s source has %s\n", version, src.Name(), rel.Version)
	if _, ok := update.Parse(version); !ok {
		fmt.Println("This is a development build: it is not replaced by releases.")
		return nil
	}
	if !newer {
		// The service may still run an older version: an update installed this one and is
		// holding the restart back until nothing needs you.
		if d := runningAgent(dir); d != nil && !*check && update.Newer(d.Version, version) {
			fmt.Printf("Up to date, but the service still runs %s.\n", d.Version)
			if err := restartAllowed(); err != nil {
				return fmt.Errorf("%w. Nothing was changed", err)
			}
			return restartService(*noRestart, "this binary")
		}
		fmt.Println("Up to date.")
		return nil
	}
	if *check {
		fmt.Printf("%s is available: run `outpost-host update`.\n", rel.Version)
		return nil
	}
	if err := restartAllowed(); err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	actx, acancel := context.WithTimeout(ctx, 15*time.Minute)
	defer acancel()
	if err := u.Apply(actx, rel); err != nil {
		return err
	}
	fmt.Printf("Installed %s at %s (the previous binary is kept at %s).\n", rel.Version, bin, update.PrevPath(bin))
	// Something may have started during the download: check again just before the restart.
	if err := restartAllowed(); err != nil {
		return fmt.Errorf("%w. The running service restarts into %s by itself, at a check once nothing is running", err, rel.Version)
	}
	return restartService(*noRestart, "the new binary")
}

// defaultUpdateWait is how long `outpost-host update` waits for running turns and background
// tasks before it gives up.
const defaultUpdateWait = 30 * time.Minute

// updatePoll is how often `outpost-host update` looks again while it waits.
var updatePoll = 2 * time.Second

// awaitRestart returns once restarting the service cuts nothing short. Without force it waits
// for running turns and background tasks to finish, until deadline; new turns may start
// meanwhile, and the check that lets the restart go is the last one. A session waiting on the
// person needs --force, because the agent that asked goes with the process: a question can
// still be answered afterwards, an approval, plan or form cannot. --force restarts at once,
// with a warning.
func awaitRestart(ctx context.Context, dir string, noRestart, force bool, deadline time.Time, wait time.Duration) error {
	if noRestart || runningAgent(dir) == nil {
		// With no agent running, nothing can take an answer now: recovery settles what is open
		// when it starts.
		return nil
	}
	busy := func(ctx context.Context) (update.Hold, []string, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		a, names, err := session.BusyIn(ctx, filepath.Join(dir, "sessions.db"))
		return hold(a), names, err
	}
	return waitQuiet(ctx, busy, force, deadline, wait, updatePoll, os.Stderr)
}

// waitQuiet is awaitRestart's decision, given a way to read what is held up.
func waitQuiet(ctx context.Context, busy func(context.Context) (update.Hold, []string, error), force bool,
	deadline time.Time, wait, poll time.Duration, out io.Writer) error {
	shown := ""
	for first := true; ; first = false {
		h, names, err := busy(ctx)
		switch {
		case err != nil && force:
			fmt.Fprintf(out, "warning: cannot tell what the restart would interrupt: %v\n", err)
			return nil
		case err != nil:
			if !time.Now().Before(deadline) {
				return fmt.Errorf("not restarting: cannot tell what the restart would interrupt (%v). "+
					"Run with --force to restart anyway", err)
			}
			if s := "cannot read the sessions: " + err.Error(); s != shown {
				fmt.Fprintf(out, "%s; trying again…\n", s)
				shown = s
			}
		case force:
			forceWarning(h, out)
			return nil
		case h.Quiet():
			if shown != "" {
				fmt.Fprintln(out, "Nothing is running now.")
			}
			return nil
		case h.NeedYou > 0 && first:
			return fmt.Errorf("not restarting: %s. Answer them first, or run with --force: a pending approval, plan or form "+
				"is lost when the agent restarts (a question can still be answered)", describe(h, names))
		case !time.Now().Before(deadline):
			return fmt.Errorf("not restarting: still %s after waiting %s. Run it again once they finish, "+
				"give it longer with --wait, or restart now with --force (a turn cut short is picked up again "+
				"where the agent can resume it)", describe(h, names), wait)
		default:
			if s := describe(h, names); s != shown {
				fmt.Fprintf(out, "waiting for %s… (up to %s more; Ctrl-C stops)\n", s, time.Until(deadline).Round(time.Second))
				shown = s
			}
		}
		if !sleep(ctx, min(poll, max(time.Until(deadline), 0))) {
			return errors.New("stopped waiting")
		}
	}
}

// describe is h for a person, with the sessions it counts: "1 turn running (Librarian)".
func describe(h update.Hold, names []string) string {
	if len(names) == 0 {
		return h.String()
	}
	return h.String() + " (" + strings.Join(names, ", ") + ")"
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// runningAgent is what the running agent says about itself, or nil when none is running.
func runningAgent(dir string) *config.Status {
	st, err := config.LoadStatus(dir)
	if err != nil || !procgroup.Alive(st.PID) {
		return nil
	}
	return st
}

// forceWarning is what --force says before it restarts regardless.
func forceWarning(h update.Hold, warn io.Writer) {
	if h.Quiet() {
		return
	}
	fmt.Fprintf(warn, "warning: restarting although %s; ", h)
	if h.NeedYou > 0 {
		fmt.Fprint(warn, "requests the agent can no longer take are marked as interrupted, and ")
	}
	if h.Background > 0 {
		fmt.Fprint(warn, "background tasks are stopped, and ")
	}
	fmt.Fprintln(warn, "a turn cut short is picked up again where the agent can resume it.")
}

// restartService restarts the installed service so it runs what is now on disk.
func restartService(skip bool, what string) error {
	if skip {
		return nil
	}
	restarted, err := install.Restart(hostenv.Host().Home, install.Exec)
	switch {
	case err != nil:
		return fmt.Errorf("%s is in place, but restarting the service failed: %w", what, err)
	case restarted:
		fmt.Println("Restarted the service.")
	default:
		fmt.Println("No running service to restart.")
	}
	return nil
}

func binaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	noStart := fs.Bool("no-start", false, "write the unit only")
	_ = fs.Parse(args)
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	if _, err := config.LoadDevice(dir); err != nil {
		return err
	}
	bin, err := binaryPath()
	if err != nil {
		return err
	}
	env := map[string]string{}
	for _, name := range append([]string{"OUTPOST_CONTROL_PLANE", "OUTPOST_ISSUER", "OUTPOST_CONFIG_DIR", "OUTPOST_WIRE_LOG"}, update.ServiceEnv...) {
		if v := os.Getenv(name); v != "" {
			env[name] = v
		}
	}
	notes, err := install.Install(install.Spec{Binary: bin, Env: env, Home: hostenv.Host().Home}, !*noStart, install.Exec)
	printInstallNotes(os.Stdout, os.Stderr, notes)
	return err
}

// printInstallNotes prints notes to stdout, and a warning and the lines after it to stderr: the
// install script discards stdout, and a warning must still reach the user.
func printInstallNotes(stdout, stderr io.Writer, notes []string) {
	w := stdout
	for _, n := range notes {
		if strings.HasPrefix(n, "warning:") {
			w = stderr
		}
		fmt.Fprintln(w, n)
	}
}

// cmdUninstall removes the service and the binaries the installer and the updater left: the
// agent, the previous one kept for a rollback, and a half-written update beside them.
func cmdUninstall(_ []string) error {
	home := hostenv.Host().Home
	paths := install.BinaryPaths(home, ownExecutables())
	notes, err := install.Uninstall(home, install.Exec)
	removed, rerr := install.RemoveBinaries(paths)
	for _, n := range append(notes, removed...) {
		fmt.Println(n)
	}
	if err != nil {
		if rerr != nil {
			return fmt.Errorf("%w (%v)", err, rerr)
		}
		return err
	}
	return rerr
}

// ownExecutables is this process's program, and the file it points at when that program is a
// symlink. Install records the target, so both names have to go.
func ownExecutables() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	out := []string{exe}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != exe {
		out = append(out, resolved)
	}
	return out
}

func cmdStatus(_ []string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	fmt.Printf("outpost-host %s (%s/%s)\nstate dir: %s\n", version, runtime.GOOS, runtime.GOARCH, dir)
	dev, err := config.LoadDevice(dir)
	if err != nil {
		fmt.Println("enrolment: not enrolled (run `outpost-host enrol`)")
	} else {
		name := dev.Name
		if name == "" {
			name = "(not registered with the control plane)"
		}
		fmt.Printf("device: %s %s\ncontrol plane: %s\nissuer: %s\nenrolled: %s\n", dev.DeviceID, name, dev.ControlPlane, dev.Issuer,
			dev.EnrolledAt.Format(time.RFC3339))
		if st, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID); err == nil {
			if _, err := st.Get(); err == nil {
				fmt.Printf("refresh token: stored (%s)\n", st.Kind())
			} else {
				fmt.Printf("refresh token: missing (%v)\n", err)
			}
		}
	}
	fmt.Println("service:", install.ServiceState(hostenv.Host().Home, install.Exec))
	if s, err := config.LoadStatus(dir); err == nil {
		alive := procgroup.Alive(s.PID)
		line := fmt.Sprintf("daemon: %s since %s (pid %d", s.State, s.Since.Format(time.RFC3339), s.PID)
		if !alive {
			line += ", not running"
		}
		line += fmt.Sprintf(", %d connects)", s.Connects)
		fmt.Println(line)
		if s.LastError != "" {
			fmt.Println("last error:", s.LastError)
		}
	}
	fmt.Println("updates:", updateLine(dir))
	fmt.Println("release keys:", releaseKeysLine())
	return nil
}

// updateLine is what the updater last did, in a line.
func updateLine(dir string) string {
	s, err := update.LoadState(dir)
	if err != nil {
		s = nil
	}
	return waitingNote(s) + updateSummary(s) + rollbackNote(s)
}

// waitingNote is what a release that is ready to go in waits for, first: it is why the
// machine is not on the newest version yet.
func waitingNote(s *update.State) string {
	if s == nil || s.Waiting == "" {
		return ""
	}
	return fmt.Sprintf("waiting — %s (%s goes in after); ", s.Waiting, s.WaitingFor)
}

// rollbackNote is what probation and the last rollback left, whether or not updates are on.
func rollbackNote(s *update.State) string {
	if s == nil {
		return ""
	}
	note := ""
	if p := s.Pending; p != nil {
		note += fmt.Sprintf("; %s is on probation (goes back to %s unless it connects)", p.Version, p.From)
	}
	if s.RolledBack != "" {
		note += fmt.Sprintf("; rolled back from %s to %s at %s: %s", s.RolledBack, s.RolledBackTo, s.RolledBackAt.Format(time.RFC3339), s.RollbackReason)
	}
	return note
}

func updateSummary(s *update.State) string {
	if reason := update.Disabled(version, false, os.Getenv); reason != "" {
		return "off (" + reason + ")"
	}
	if s == nil || s.Current != version {
		return "on, not checked yet"
	}
	if s.Result == update.ResultOff {
		return "off (" + s.Reason + ")"
	}
	line := "on, " + s.Source + " source"
	if !s.CheckedAt.IsZero() && s.Latest != "" {
		line += fmt.Sprintf("; %s as of %s (latest %s)", s.Result, s.CheckedAt.Format(time.RFC3339), s.Latest)
	} else if s.Result == update.ResultFailed {
		line += "; last check failed at " + s.CheckedAt.Format(time.RFC3339)
	} else {
		line += "; not checked yet"
	}
	if s.Error != "" {
		line += "; error: " + s.Error
	}
	if !s.UpdatedAt.IsZero() {
		line += fmt.Sprintf("; updated from %s at %s", s.UpdatedFrom, s.UpdatedAt.Format(time.RFC3339))
	}
	return line
}

// releaseKeysLine lists the keys this build accepts release signatures from (README.md lists
// the same fingerprints).
func releaseKeysLine() string {
	var parts []string
	for _, k := range update.ReleaseKeys() {
		parts = append(parts, k.Name+" "+update.Fingerprint(k.Key))
	}
	return strings.Join(parts, ", ")
}

func cmdLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	follow := fs.Bool("f", false, "follow")
	lines := fs.Int("n", 200, "lines")
	_ = fs.Parse(args)
	name, cargs, err := install.LogsCommand(hostenv.Host().Home, *follow, *lines)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, cargs...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func cmdUnenrol(_ []string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	dev, err := config.LoadDevice(dir)
	if err != nil {
		return err
	}
	// Stop the agent before deleting the sign-in. It rotates the refresh token and writes the
	// new one back; a token deleted underneath it is replaced, and the next enrol then skips
	// the browser ("Already signed in").
	notes, uerr := install.Uninstall(hostenv.Host().Home, install.Exec)
	for _, n := range notes {
		fmt.Println(n)
	}
	if uerr != nil {
		fmt.Printf("warning: removing the service: %v\n", uerr)
	}
	release, err := claimInstance(dir, instanceHandover)
	if err != nil {
		return fmt.Errorf("the host agent is still running, so the sign-in was left in place: %w", err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if st, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID); err == nil {
		if refresh, err := st.Get(); err == nil {
			ep := enrol.Discover(ctx, httpClient, dev.Issuer)
			if err := enrol.Revoke(ctx, httpClient, ep, dev.ClientID, refresh); err != nil {
				fmt.Printf("warning: revoking the sign-in failed (%v); remove the device in the web app to cut it off\n", err)
			} else {
				fmt.Println("revoked the sign-in (Keycloak offline session)")
			}
		}
	}
	if err := forgetLocalSignIn(dir, dev); err != nil {
		return err
	}
	fmt.Printf("unenrolled device %s; delete it in the web app to remove it there too\n", dev.DeviceID)
	return nil
}

// forgetLocalSignIn removes the enrolment and every copy of its refresh token. It fails if
// either is still readable, so a later enrol cannot reuse the sign-in. The machine's own key
// (noise.json) stays, so browsers that pinned it still know it. The trusted keys were for the
// account being left.
func forgetLocalSignIn(dir string, dev *config.Device) error {
	if err := forgetRefreshToken(dir, dev); err != nil {
		return err
	}
	for _, name := range []string{"device.json", "credentials.json", "status.json", "peers.json"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing %s: %w", name, err)
		}
	}
	if _, err := config.LoadDevice(dir); !errors.Is(err, config.ErrNotEnrolled) {
		if err == nil {
			return errors.New("the local enrolment is still on disk")
		}
		return fmt.Errorf("the local enrolment is still on disk: %w", err)
	}
	return nil
}

// forgetRefreshToken deletes the refresh token from the file and, when that is where this
// machine kept it, from the keychain. A copy left behind is an error: enrol would read it and
// register again without a new sign-in.
func forgetRefreshToken(dir string, dev *config.Device) error {
	file, err := config.OpenStore(dir, "file", dev.DeviceID)
	if err != nil {
		return err
	}
	if err := file.Delete(); err != nil {
		return fmt.Errorf("deleting the stored token: %w", err)
	}
	if dev.CredentialStore == "keychain" {
		kc, err := config.OpenStore(dir, "keychain", dev.DeviceID)
		if err != nil {
			return err
		}
		if err := kc.Delete(); err != nil {
			return fmt.Errorf("deleting the stored token: %w", err)
		}
		if _, err := kc.Get(); !errors.Is(err, config.ErrNoToken) {
			if err == nil {
				return errors.New("the keychain still has the refresh token")
			}
			return fmt.Errorf("deleting the stored token: %w", err)
		}
	}
	if _, err := file.Get(); !errors.Is(err, config.ErrNoToken) {
		if err == nil {
			return errors.New("credentials.json still has the refresh token")
		}
		return fmt.Errorf("deleting the stored token: %w", err)
	}
	return nil
}

// devDeviceID is the device id of a machine that is not enrolled (dev mode): kept in the state
// directory so pairings survive a restart, and made when there is none.
func devDeviceID(dir string) (string, error) {
	path := filepath.Join(dir, "dev-device-id")
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data)), nil
	}
	id := "dev-" + wire.NewUUID()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return id, os.WriteFile(path, []byte(id+"\n"), 0o600)
}

func cmdBrowsers(args []string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	store := &peer.Store{Dir: dir}
	if len(args) == 0 || args[0] == "list" {
		peers := store.List()
		if len(peers) == 0 {
			fmt.Println("No browser has connected to this machine yet. Sign in at the web app and open it.")
			return nil
		}
		for _, p := range peers {
			if p.Grant != nil {
				if !p.Active(time.Now()) {
					continue
				}
				fmt.Printf("%s  %-28s granted %s, %s (turn off in Preferences)\n", p.ClientID, p.Name, p.AddedAt.Local().Format("2006-01-02 15:04"),
					strings.Join(p.Scopes, "+"))
				continue
			}
			fmt.Printf("%s  %-28s since %s\n", p.ClientID, p.Name, p.AddedAt.Local().Format("2006-01-02 15:04"))
		}
		return nil
	}
	if args[0] != "forget" || len(args) != 2 {
		return errors.New("usage: outpost-host browsers [list] | forget <id>")
	}
	found, err := store.Revoke(args[1])
	if err == nil && !found {
		err = errors.New("no browser with that id")
	}
	if err == nil {
		fmt.Println("Forgotten. Its open sessions close within a few seconds. It is trusted again the next time you sign in on it.")
	}
	return err
}
