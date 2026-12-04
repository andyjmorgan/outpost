// Command outpost is the Outpost server: the relay hosts dial out to, the socket browsers
// connect to, the small API around them, and the web client.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/server"
	"github.com/andyjmorgan/outpost/internal/webapp"
)

// version is set at build time: -ldflags "-X main.version=<sha>".
var version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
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
	addr := flag.String("addr", env("OUTPOST_ADDR", "127.0.0.1:8080"), "listen address")
	web := flag.String("web", env("OUTPOST_WEB", ""), "directory of the built web client to serve")
	downloads := flag.String("downloads", env("OUTPOST_DOWNLOADS", ""), "directory of agent binaries to serve with the install script")
	dev := flag.Bool("dev", false, "no sign-in: every host and browser is one account (loopback only)")
	issuer := flag.String("oidc-issuer", env("OUTPOST_OIDC_ISSUER", ""), "OpenID Connect issuer URL")
	audience := flag.String("oidc-audience", env("OUTPOST_OIDC_AUDIENCE", "outpost"), "audience access tokens must carry")
	webClient := flag.String("web-client-id", env("OUTPOST_WEB_CLIENT_ID", "outpost"), "OAuth client the web client signs in with")
	hostClient := flag.String("host-client-id", env("OUTPOST_HOST_CLIENT_ID", "outpost-host"), "OAuth client host agents sign in with")
	otherClients := flag.Bool("accept-other-clients", env("OUTPOST_ACCEPT_OTHER_CLIENTS", "") == "true",
		"accept user tokens from clients other than the web client (the MCP service forwards claude.ai's, whose client id is registered on the fly)")
	githubClient := flag.String("github-client-id", env("OUTPOST_GITHUB_CLIENT_ID", ""), "GitHub OAuth app client ID (secret in OUTPOST_GITHUB_CLIENT_SECRET)")
	githubCallback := flag.String("github-callback-url", env("OUTPOST_GITHUB_CALLBACK_URL", ""), "GitHub OAuth callback URL (default: this server's /api/v1/github/callback)")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)
	ctx := context.Background()

	s := &server.Server{Logf: log.Printf, Features: server.FeaturesFromEnv(os.Environ()),
		// On unless turned off: the rollback levers for the on-device MCP and for machines
		// reaching each other. Machines learn of a change in their next directory snapshot.
		LocalMCP: switchOn("OUTPOST_LOCAL_MCP"), SiblingAccess: switchOn("OUTPOST_SIBLING_ACCESS")}
	ready := func(context.Context) error { return nil }
	switch {
	case *dev:
		host, _, err := net.SplitHostPort(*addr)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			log.Fatal(server.ErrNotLoopback)
		}
		s.Auth, s.Devices, s.AutoEnrol = server.DevAuth{}, &server.MemoryStore{}, true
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
		auth, err := server.NewOIDCAuth(ctx, *issuer, *audience, *webClient, *hostClient)
		if err != nil {
			log.Fatal(err)
		}
		auth.OtherClients = *otherClients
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
	if *web != "" {
		s.Web = webapp.Handler(*web)
	}
	if *githubClient != "" {
		secret := os.Getenv("OUTPOST_GITHUB_CLIENT_SECRET")
		if secret == "" {
			log.Fatal("set OUTPOST_GITHUB_CLIENT_SECRET with --github-client-id")
		}
		s.GitHub = &server.GitHub{ClientID: *githubClient, ClientSecret: secret, CallbackURL: *githubCallback}
		log.Printf("GitHub sign-in on (app %s)", *githubClient)
	}
	log.Printf("switches: local MCP %t, sibling access %t", s.LocalMCP, s.SiblingAccess)
	for name := range s.Features {
		log.Printf("feature on: %s", name)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		c, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := ready(c); err != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	if *downloads != "" {
		inst := server.Installer(*downloads)
		mux.Handle("GET /install.sh", inst)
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
	if provider != nil {
		stop, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()
		go func() {
			<-stop.Done()
			_ = srv.Close()
		}()
	}
	err = srv.ListenAndServe()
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
