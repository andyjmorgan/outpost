// Command outpost is the Outpost server: the relay hosts dial out to, the socket browsers
// connect to, the small API around them, and the agent downloads. The web client is served on
// its own by outpost-web (AGENTS.md "Deploying the web client"); any other path here is a plain 404.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/server"
)

// version is set at build time: -ldflags "-X main.version=<sha>".
var version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return d
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil {
		return n
	}
	return def
}

// mib is n MiB in bytes, keeping zero (the default) and below zero (no limit) as they are.
func mib(n int) int64 {
	if n <= 0 {
		return int64(n)
	}
	return int64(n) << 20
}

// switchOn reads an on-by-default switch: off only when set to off, false, 0 or no.
func switchOn(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "agent-release" {
		os.Exit(agentReleaseCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	addr := flag.String("addr", env("OUTPOST_ADDR", "127.0.0.1:8080"), "listen address")
	downloads := flag.String("downloads", env("OUTPOST_DOWNLOADS", ""), "directory of agent binaries to serve with the install script")
	releasesURL := flag.String("agent-releases-url", env(EnvAgentReleasesURL, ""), "where published agent releases are (<url>/<version>/<file>), fetched when a target version is set")
	agentCache := flag.String("agent-cache", env("OUTPOST_AGENT_CACHE", ""), "directory for verified agent releases fetched from --agent-releases-url (default: under the temp directory)")
	dev := flag.Bool("dev", false, "no sign-in: every host and browser is one account (loopback only)")
	issuer := flag.String("oidc-issuer", env("OUTPOST_OIDC_ISSUER", ""), "OpenID Connect issuer URL")
	audience := flag.String("oidc-audience", env("OUTPOST_OIDC_AUDIENCE", "outpost"), "audience access tokens must carry")
	webClient := flag.String("web-client-id", env("OUTPOST_WEB_CLIENT_ID", "outpost"), "OAuth client the web client signs in with")
	hostClient := flag.String("host-client-id", env("OUTPOST_HOST_CLIENT_ID", "outpost-host"), "OAuth client host agents sign in with")
	otherClients := flag.Bool("accept-other-clients", env("OUTPOST_ACCEPT_OTHER_CLIENTS", "") == "true",
		"accept user tokens from clients other than the web client (the MCP service forwards claude.ai's, whose client id is registered on the fly)")
	githubClient := flag.String("github-client-id", env("OUTPOST_GITHUB_CLIENT_ID", ""), "GitHub OAuth app client ID (secret in OUTPOST_GITHUB_CLIENT_SECRET)")
	meshListen := flag.String("mesh-listen", env("OUTPOST_MESH_LISTEN", ""), "address the other server processes reach this one on (for example :9090); empty when this is the only process")
	meshAdvertise := flag.String("mesh-advertise", env("OUTPOST_MESH_ADVERTISE", ""), "host:port the other server processes dial for this one (its pod IP and the mesh port)")
	drainSettle := flag.Duration("drain-settle", envDuration("OUTPOST_DRAIN_SETTLE", 5*time.Second), "on SIGTERM, how long to keep serving while the load balancer stops sending new connections")
	drainGrace := flag.Duration("drain-grace", envDuration("OUTPOST_DRAIN_GRACE", 30*time.Second), "on SIGTERM, how long machines and clients have to move to another process")
	maxClientSockets := flag.Int("max-client-sockets", envInt("OUTPOST_MAX_CLIENT_SOCKETS", server.DefaultMaxClientSockets), "how many client sockets one account may have open at this process at once (0: the default; below zero: no limit)")
	accountQueue := flag.Int("account-queue-mib", envInt("OUTPOST_ACCOUNT_QUEUE_MIB", server.DefaultAccountQueueBytes>>20), "how many MiB one account may have waiting for slow readers at this process before its channel is closed for falling behind (0: the default; below zero: no limit)")
	refusedDials := flag.Int("refused-dials", envInt("OUTPOST_REFUSED_DIALS", server.DefaultRefusedDials), "how many dials one account may have refused per minute at this process (machines that are not its own or not online) before its dials wait (0: the default; below zero: no limit)")
	memoryShed := flag.String("memory-shed", env("OUTPOST_MEMORY_SHED", ""), "refuse new machine and client sockets from this percentage of the memory limit (cgroup v2, else GOMEMLIMIT), 1 to 99, or off (default 85)")
	githubCallback := flag.String("github-callback-url", env("OUTPOST_GITHUB_CALLBACK_URL", ""), "GitHub OAuth callback URL (default: this server's /api/v1/github/callback)")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)
	ctx := context.Background()
	shedAt, err := server.ParseMemoryShed(*memoryShed)
	if err != nil {
		log.Fatal(err)
	}

	s := &server.Server{Logf: log.Printf, Features: server.FeaturesFromEnv(os.Environ()),
		// On unless turned off: the rollback levers for the on-device MCP and for machines
		// reaching each other. Machines learn of a change in their next directory snapshot.
		LocalMCP: switchOn("OUTPOST_LOCAL_MCP"), SiblingAccess: switchOn("OUTPOST_SIBLING_ACCESS"),
		MaxClientSockets: *maxClientSockets, MemoryShed: shedAt,
		AccountQueueBytes: mib(*accountQueue), RefusedDials: *refusedDials}
	ready := func(context.Context) error { return nil }
	switch {
	case *dev:
		host, _, err := net.SplitHostPort(*addr)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			log.Fatal(server.ErrNotLoopback)
		}
		// Group names are kept sealed, so even the in-memory store needs a key: a new one each run.
		devKey := make([]byte, 32)
		if _, err := rand.Read(devKey); err != nil {
			log.Fatal(err)
		}
		devSealer, err := server.NewSealer(base64.StdEncoding.EncodeToString(devKey))
		if err != nil {
			log.Fatal(err)
		}
		s.Auth, s.Devices, s.AutoEnrol = server.DevAuth{}, &server.MemoryStore{Sealer: devSealer}, true
		// One process and nowhere to move to: stop at once.
		*drainSettle, *drainGrace = 0, 0
		log.Printf("dev mode: no sign-in")
	case *issuer == "":
		log.Fatal("set --oidc-issuer (or OUTPOST_OIDC_ISSUER), or run with --dev on a loopback address")
	default:
		dsn := os.Getenv("OUTPOST_DATABASE_URL")
		if dsn == "" {
			log.Fatal("set OUTPOST_DATABASE_URL to a PostgreSQL connection string")
		}
		store, err := server.OpenPostgres(ctx, dsn)
		if err != nil {
			log.Fatalf("database: %v", err)
		}
		// What the server keeps that identifies people (GitHub tokens and logins, machine names,
		// device tokens) is sealed with this key, and sealed rows do not open without it, so it
		// is required: `openssl rand -base64 32`, kept beside the DSN.
		sealer, err := server.NewSealer(os.Getenv("OUTPOST_DATA_KEY"))
		if err != nil {
			log.Fatalf("set OUTPOST_DATA_KEY: %v", err)
		}
		if err := store.UseSealer(ctx, sealer); err != nil {
			log.Fatalf("database: %v", err)
		}
		auth, err := server.NewOIDCAuth(ctx, *issuer, *audience, *webClient, *hostClient)
		if err != nil {
			log.Fatal(err)
		}
		auth.OtherClients = *otherClients
		id, secret := os.Getenv("OUTPOST_KEYCLOAK_ADMIN_CLIENT_ID"), os.Getenv("OUTPOST_KEYCLOAK_ADMIN_CLIENT_SECRET")
		if id != "" && secret != "" {
			s.Keycloak, err = server.NewKeycloakAdmin(*issuer, os.Getenv("OUTPOST_KEYCLOAK_ADMIN_URL"), id, secret)
			if err != nil {
				log.Fatal(err)
			}
			// Ending a removed machine's sign-in (remove_ends_signin) reads the host client's
			// offline sessions, by Keycloak's internal id for it: set here, or looked up.
			s.Keycloak.HostClientID, s.Keycloak.HostClientUUID = *hostClient, os.Getenv("OUTPOST_KEYCLOAK_HOST_CLIENT_UUID")
		} else {
			log.Print("account deletion unavailable: configure OUTPOST_KEYCLOAK_ADMIN_CLIENT_ID and OUTPOST_KEYCLOAK_ADMIN_CLIENT_SECRET")
		}
		if value := os.Getenv("OUTPOST_MAX_ACCESS_TOKEN_LIFETIME"); value != "" {
			s.AccessTokenLifetime, err = time.ParseDuration(value)
			if err != nil || s.AccessTokenLifetime <= 0 {
				log.Fatal("OUTPOST_MAX_ACCESS_TOKEN_LIFETIME must be a positive duration")
			}
		}
		s.Auth, s.Devices, ready = auth, store, store.Ping
	}
	if s.Features.On(server.FeatureAPNS) {
		apns, err := server.NewAPNS(os.Getenv("OUTPOST_APNS_TEAM_ID"), os.Getenv("OUTPOST_APNS_KEY_ID"),
			env("OUTPOST_APNS_TOPIC", "com.andyjmorgan.outpost"), os.Getenv("OUTPOST_APNS_KEY_FILE"))
		if err != nil {
			log.Fatal(err)
		}
		s.APNS = apns
	}
	if *githubClient != "" {
		secret := os.Getenv("OUTPOST_GITHUB_CLIENT_SECRET")
		if secret == "" {
			log.Fatal("set OUTPOST_GITHUB_CLIENT_SECRET with --github-client-id")
		}
		s.GitHub = &server.GitHub{ClientID: *githubClient, ClientSecret: secret, CallbackURL: *githubCallback}
		log.Printf("GitHub sign-in on (app %s)", *githubClient)
	}
	if (*meshListen == "") != (*meshAdvertise == "") {
		log.Fatal("set --mesh-listen and --mesh-advertise together")
	}
	s.MeshListen, s.MeshAdvertise = *meshListen, *meshAdvertise
	if err := s.Start(); err != nil {
		log.Fatalf("mesh: %v", err)
	}
	go s.RunMemoryGuard(ctx)
	log.Printf("switches: local MCP %t, sibling access %t", s.LocalMCP, s.SiblingAccess)
	for name := range s.Features {
		log.Printf("feature on: %s", name)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		c, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		// Not ready once asked to stop: the load balancer sends new connections elsewhere while
		// the sockets already here are moved off (Server.Drain).
		if err := ready(c); err != nil || !s.Ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	if *downloads != "" || *releasesURL != "" {
		// The agents this server offers: the target version set in the database (`outpost
		// agent-release`), fetched from the releases URL and verified, or the image's own.
		releases := &server.AgentReleases{Dir: *downloads, BaseURL: *releasesURL, CacheDir: *agentCache,
			Auth: s.Auth, Devices: s.Devices, ServerVersion: version, Logf: log.Printf}
		if v, ok := s.Devices.(server.AgentVersions); ok {
			releases.Versions = v
		}
		s.AgentReleases = releases
		go releases.Run(ctx)
		inst := releases.Handler()
		mux.Handle("GET /install.sh", inst)
		mux.Handle("GET /install.ps1", inst)
		mux.Handle("GET /download/", inst)
		mux.Handle("GET /api/v1/agent/latest", inst)
	}
	mux.Handle("/", s.Handler())
	log.Printf("outpost %s listening on %s", version, *addr)
	provider, err := s.StartMetricExport(ctx, version)
	if err != nil {
		log.Fatalf("telemetry: %v", err)
	}
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	stop, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	drained := make(chan struct{})
	go func() {
		<-stop.Done()
		// Move the machines and clients off first, so a restart is not an outage for them.
		// The pod's termination grace period must be longer than settle and grace together.
		s.Drain(*drainSettle, *drainGrace)
		_ = srv.Close()
		close(drained)
	}()
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-drained
	}
	if provider != nil {
		flush, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if e := provider.Shutdown(flush); e != nil {
			log.Printf("flushing telemetry: %v", e)
		}
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
