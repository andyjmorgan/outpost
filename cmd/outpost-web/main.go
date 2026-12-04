// Command outpost-web serves the Outpost web client on its own, so the client can be deployed
// without restarting the server that holds every machine's and browser's socket.
//
// It serves the built client exactly as `outpost --web` does (the same handler, headers and
// CSP). The rest of the public host (/api/, the sockets under it, /install.sh and /download/)
// belongs to the server and is routed there in front of this, by path. Should one of those reach
// this process anyway, it answers 404 rather than the client's index.html, so a routing mistake
// is loud (and `curl …/install.sh | sh` never runs HTML). The server's /healthz and /readyz are
// for the cluster only and are not routed publicly; /healthz is a 404 here too.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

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

// handler is the whole of outpost-web: the probes, the server's paths refused, and the client.
func handler(dir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	// Ready once there is a client to serve.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
			http.Error(w, "no index.html", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	notHere := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
	}
	for _, p := range []string{"/api/", "/healthz", "/install.sh", "/download/"} {
		mux.HandleFunc(p, notHere)
	}
	mux.Handle("/", webapp.Handler(dir))
	return mux
}

func main() {
	addr := flag.String("addr", env("OUTPOST_WEB_ADDR", "127.0.0.1:8080"), "listen address")
	dir := flag.String("web", env("OUTPOST_WEB", "web/dist"), "directory of the built web client")
	drain := flag.Duration("drain", 5*time.Second, "how long to keep serving after SIGTERM, while the endpoint is taken out of rotation")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)
	if _, err := os.Stat(filepath.Join(*dir, "index.html")); err != nil {
		log.Fatalf("no web client in %s: %v", *dir, err)
	}

	srv := &http.Server{Addr: *addr, Handler: handler(*dir), ReadHeaderTimeout: 10 * time.Second}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-stop.Done()
		// A rolling update sends SIGTERM while the endpoint may still be in rotation upstream:
		// keep answering for a moment, then finish what is in flight.
		log.Printf("stopping in %s", *drain)
		time.Sleep(*drain)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	log.Printf("outpost-web %s serving %s on %s", version, *dir, *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	// ListenAndServe returns as soon as Shutdown starts; wait for the requests in flight.
	<-stopped
}
