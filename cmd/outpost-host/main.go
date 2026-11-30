// Command outpost-host is the Outpost host agent: it runs on your machine as you, keeps
// one outbound WebSocket to the control plane, and serves processes, files, git and terminals
// to your workspace rooms. See docs/host-agent.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/config"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/enrol"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/install"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// version is set at build time: -ldflags "-X main.version=<sha>".
var version = "dev"

const usage = `outpost-host: the Outpost host agent

Usage:
  outpost-host enrol      sign this machine in (device code) and register it
  outpost-host install    run the agent as a user service (systemd --user / launchd)
  outpost-host run        run the agent in the foreground
  outpost-host pair       print a single-use link that pairs one browser with this machine
  outpost-host peers      list paired browsers; "peers approve <id>" and "peers revoke <id>"
  outpost-host status     enrolment, service and connection state
  outpost-host logs       the service's log (-f to follow)
  outpost-host unenrol    revoke the sign-in, remove the service and local state
  outpost-host uninstall  remove the service only
  outpost-host version

Environment: OUTPOST_CONTROL_PLANE, OUTPOST_ISSUER, OUTPOST_CONFIG_DIR (default ~/.config/outpost-host).
Run "outpost-host <command> -h" for a command's flags.
`

func main() {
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
	case "install":
		err = cmdInstall(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "pair":
		err = cmdPair(args)
	case "peers":
		err = cmdPeers(args)
	case "status":
		err = cmdStatus(args)
	case "logs":
		err = cmdLogs(args)
	case "unenrol", "unenroll":
		err = cmdUnenrol(args)
	case "open-url":
		// What BROWSER and the xdg-open shim run in a child of the agent (internal).
		os.Exit(openurl.RunHelper(args, os.Getenv, os.Stderr))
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

func cmdEnrol(args []string) error {
	fs := flag.NewFlagSet("enrol", flag.ExitOnError)
	controlPlane := fs.String("control-plane", "", "control plane URL (default $OUTPOST_CONTROL_PLANE or "+config.DefaultControlPlane+")")
	issuer := fs.String("issuer", "", "OIDC issuer (default $OUTPOST_ISSUER or "+config.DefaultIssuer+")")
	clientID := fs.String("client-id", config.DefaultClientID, "OAuth client id")
	store := fs.String("store", "auto", "where the refresh token goes: auto, keychain or file")
	force := fs.Bool("force", false, "sign in again even when the stored sign-in still works")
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
	dev.Issuer = pick(*issuer, os.Getenv("OUTPOST_ISSUER"), dev.Issuer, config.DefaultIssuer)
	dev.ControlPlane = pick(*controlPlane, os.Getenv("OUTPOST_CONTROL_PLANE"), dev.ControlPlane, config.DefaultControlPlane)
	dev.ClientID = *clientID
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ep := enrol.Discover(ctx, httpClient, dev.Issuer)

	var tokens *enrol.Tokens
	var st config.Store
	if !*force && dev.CredentialStore != "" {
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
	fmt.Printf("Signed in. Device %s; refresh token in the %s store.\n", dev.DeviceID, dev.CredentialStore)

	facts := hostenv.Host()
	a := agent.New(agent.Options{DeviceID: dev.DeviceID, Version: version, Env: func() []string { return os.Environ() }})
	reg, err := enrol.Register(ctx, httpClient, dev.ControlPlane, tokens.AccessToken, enrol.Registration{
		DeviceID: dev.DeviceID, Hostname: facts.Hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, User: facts.User,
		AgentVersion: version, Capabilities: a.Capabilities(),
	})
	switch {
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
	fmt.Println("Next: outpost-host install   (or outpost-host run to try it in the foreground)")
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

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	controlPlane := fs.String("control-plane", "", "control plane URL (default: the enrolment's)")
	hub := fs.String("hub", "", "connect to this ws(s) URL instead (a dev hub)")
	insecure := fs.Bool("insecure-no-auth", false, "no bearer token (only with --hub ws://<loopback>)")
	noLoginEnv := fs.Bool("no-login-env", false, "do not capture the login shell's environment for children")
	noOpenURL := fs.Bool("no-open-url", false, "do not catch the URLs children open (BROWSER, xdg-open) as login links")
	terminalIdle := fs.Duration("terminal-idle", process.DefaultTerminalIdle, "close a terminal after this long without input or output (0: never)")
	_ = fs.Parse(args)
	idle := *terminalIdle
	if idle <= 0 {
		idle = -1 // never
	}

	dir, err := config.Dir()
	if err != nil {
		return err
	}
	dev, devErr := config.LoadDevice(dir)
	var target string
	var tokens conn.TokenSource
	switch {
	case *insecure:
		u, err := url.Parse(*hub)
		if *hub == "" || err != nil || u.Scheme != "ws" || !isLoopback(u.Hostname()) {
			return errors.New("--insecure-no-auth is only honoured with --hub ws://127.0.0.1:PORT/… (plain ws on loopback)")
		}
		target = *hub
		if dev == nil {
			id, err := devDeviceID(dir, true)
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
		store, err := config.OpenStore(dir, dev.CredentialStore, dev.DeviceID)
		if err != nil {
			return err
		}
		ts := &enrol.TokenSource{Client: httpClient, ClientID: dev.ClientID, Store: store}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		ts.Endpoint = enrol.Discover(ctx, httpClient, pick(os.Getenv("OUTPOST_ISSUER"), dev.Issuer, config.DefaultIssuer))
		cancel()
		tokens = ts
		target = *hub
		if target == "" {
			if target, err = connectURL(pick(*controlPlane, os.Getenv("OUTPOST_CONTROL_PLANE"), dev.ControlPlane, config.DefaultControlPlane)); err != nil {
				return err
			}
		}
	}

	login := &hostenv.Login{Disabled: *noLoginEnv}
	openURLDir := ""
	bin, binErr := binaryPath()
	if !*noOpenURL && binErr == nil {
		openURLDir = filepath.Join(hostenv.Host().Home, ".local", "share", "outpost-host")
	}
	a := agent.New(agent.Options{DeviceID: dev.DeviceID, Version: version, Env: login.Env, DetectTools: true, StateDir: dir,
		TerminalIdle: idle, OpenURLDir: openURLDir, Binary: bin})
	status := config.Status{PID: os.Getpid(), URL: target, Version: version}
	// The agent's methods are served to paired clients over their encrypted channels. The
	// control plane's socket gets no router: it can relay to this machine, not run things on it.
	store := &peer.Store{Dir: dir}
	static, err := store.Identity()
	if err != nil {
		return err
	}
	peers := &peer.Table{HostID: dev.DeviceID, Static: static, Store: store, Router: a.Router,
		Info: func() any { return a.Hello() }, Logf: log.Printf}
	client := conn.New(conn.Config{
		URL: target, DeviceID: dev.DeviceID, Tokens: tokens, Peers: peers, Hello: a.SafeHello, UserAgent: userAgent(),
		Fatal: func(err error) bool { return errors.Is(err, enrol.ErrRevoked) || errors.Is(err, config.ErrNoToken) },
		Logf:  log.Printf,
		OnState: func(state string, err error) {
			status.State, status.Since = state, time.Now().UTC()
			if state == conn.StateConnected {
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
	// Login links carry sign-in URLs, so they go to paired clients, never to the control plane.
	a.SetNotifier(func(method string, params any) error { return peers.Notify(peer.ScopeSteer, method, params) })
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	log.Printf("outpost-host %s: device %s, connecting to %s", version, dev.DeviceID, target)
	err = client.Run(ctx)
	log.Printf("stopping: ending child processes")
	a.Shutdown(5 * time.Second)
	switch {
	case errors.Is(err, context.Canceled):
		return nil
	case errors.Is(err, conn.ErrRevoked), errors.Is(err, conn.ErrReplaced), errors.Is(err, enrol.ErrRevoked), errors.Is(err, config.ErrNoToken):
		// A deliberate stop: exit 0 so the service manager does not restart into the same answer.
		log.Printf("stopped: %v", err)
		return nil
	}
	return err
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
	for _, name := range []string{"OUTPOST_CONTROL_PLANE", "OUTPOST_ISSUER", "OUTPOST_CONFIG_DIR"} {
		if v := os.Getenv(name); v != "" {
			env[name] = v
		}
	}
	notes, err := install.Install(install.Spec{Binary: bin, Env: env, Home: hostenv.Host().Home}, !*noStart, install.Exec)
	for _, n := range notes {
		fmt.Println(n)
	}
	return err
}

func cmdUninstall(_ []string) error {
	notes, err := install.Uninstall(hostenv.Host().Home, install.Exec)
	for _, n := range notes {
		fmt.Println(n)
	}
	return err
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
		alive := syscall.Kill(s.PID, 0) == nil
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
	return nil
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
		if err := st.Delete(); err != nil {
			fmt.Printf("warning: deleting the stored token: %v\n", err)
		}
	}
	notes, err := install.Uninstall(hostenv.Host().Home, install.Exec)
	for _, n := range notes {
		fmt.Println(n)
	}
	if err != nil {
		fmt.Printf("warning: removing the service: %v\n", err)
	}
	for _, name := range []string{"device.json", "credentials.json", "status.json"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Printf("warning: %v\n", err)
		}
	}
	fmt.Printf("unenrolled device %s; delete it in the web app to remove it there too\n", dev.DeviceID)
	return nil
}

// devDeviceID is the device id of a machine that is not enrolled (dev mode): kept in the state
// directory so pairings survive a restart. create makes one when there is none.
func devDeviceID(dir string, create bool) (string, error) {
	path := filepath.Join(dir, "dev-device-id")
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data)), nil
	}
	if !create {
		return "", errors.New("this machine is not enrolled: run `outpost-host enrol` first")
	}
	id := "dev-" + wire.NewUUID()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return id, os.WriteFile(path, []byte(id+"\n"), 0o600)
}

// localDevice is this machine's device id and control plane, enrolled or dev.
func localDevice(dir string) (id, controlPlane string, err error) {
	if dev, derr := config.LoadDevice(dir); derr == nil {
		return dev.DeviceID, pick(os.Getenv("OUTPOST_CONTROL_PLANE"), dev.ControlPlane, config.DefaultControlPlane), nil
	}
	id, err = devDeviceID(dir, false)
	return id, pick(os.Getenv("OUTPOST_CONTROL_PLANE"), config.DefaultControlPlane), err
}

func parseScopes(s string) ([]string, error) {
	if s == "" || s == "all" {
		return peer.AllScopes, nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		ok := false
		for _, known := range peer.AllScopes {
			ok = ok || part == known
		}
		if !ok {
			return nil, fmt.Errorf("unknown scope %q (have: %s)", part, strings.Join(peer.AllScopes, ", "))
		}
		out = append(out, part)
	}
	return out, nil
}

func cmdPair(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	scopes := fs.String("scopes", "all", "what the paired browser may do: a comma list of "+strings.Join(peer.AllScopes, ", "))
	ttl := fs.Duration("ttl", 10*time.Minute, "how long the link stays valid")
	web := fs.String("web", "", "base URL of the web client (default: the control plane)")
	_ = fs.Parse(args)
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	id, controlPlane, err := localDevice(dir)
	if err != nil {
		return err
	}
	granted, err := parseScopes(*scopes)
	if err != nil {
		return err
	}
	store := &peer.Store{Dir: dir}
	static, err := store.Identity()
	if err != nil {
		return err
	}
	token, err := store.NewToken(granted, *ttl)
	if err != nil {
		return err
	}
	// The link's fragment carries the host key and the token. Browsers never send a fragment
	// to the server, so the control plane sees neither.
	fmt.Printf("Open this link in the browser you want to pair. It works once and expires in %s.\n\n  %s\n\n",
		ttl.String(), peer.PairingLink(pick(*web, controlPlane), id, static.Public, token))
	fmt.Printf("It grants: %s\n", strings.Join(granted, ", "))
	return nil
}

func cmdPeers(args []string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	store := &peer.Store{Dir: dir}
	if len(args) == 0 || args[0] == "list" {
		peers, pending := store.List()
		if len(peers) == 0 && len(pending) == 0 {
			fmt.Println("No paired browsers. Run `outpost-host pair` to add one.")
			return nil
		}
		for _, p := range peers {
			fmt.Printf("paired   %s  %-24s %s  (%s)\n", p.ClientID, p.Name, strings.Join(p.Scopes, ","), p.AddedAt.Format("2006-01-02"))
		}
		for _, p := range pending {
			fmt.Printf("pending  %s  asked %s\n", p.ClientID, p.SeenAt.Local().Format("2006-01-02 15:04"))
		}
		return nil
	}
	fs := flag.NewFlagSet("peers "+args[0], flag.ExitOnError)
	scopes := fs.String("scopes", "all", "scopes to grant")
	name := fs.String("name", "", "a label for this browser")
	_ = fs.Parse(args[1:])
	if fs.NArg() != 1 {
		return errors.New("usage: outpost-host peers approve|revoke <client id>")
	}
	switch args[0] {
	case "approve":
		granted, err := parseScopes(*scopes)
		if err != nil {
			return err
		}
		return store.Approve(fs.Arg(0), *name, granted)
	case "revoke":
		found, err := store.Revoke(fs.Arg(0))
		if err == nil && !found {
			err = errors.New("no paired browser with that id")
		}
		return err
	}
	return errors.New("usage: outpost-host peers [list] | approve <client id> | revoke <client id>")
}
