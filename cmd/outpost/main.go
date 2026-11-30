// Command outpost is the Outpost server: the relay hosts dial out to, the socket clients
// connect to, and the web client.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"

	"github.com/andyjmorgan/outpost/internal/server"
)

// version is set at build time: -ldflags "-X main.version=<sha>".
var version = "dev"

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	web := flag.String("web", "", "directory of the built web client to serve")
	dev := flag.Bool("dev", false, "no authentication: every host and client is one owner (loopback only)")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)

	s := &server.Server{Logf: log.Printf}
	if *web != "" {
		s.Web = http.FileServer(http.Dir(*web))
	}
	switch {
	case *dev:
		host, _, err := net.SplitHostPort(*addr)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			log.Fatal(server.ErrNotLoopback)
		}
		s.Auth = server.DevAuth{}
		log.Printf("dev mode: no authentication")
	default:
		log.Fatal("sign-in is not built yet: run with --dev on a loopback address")
	}
	log.Printf("outpost %s listening on %s", version, *addr)
	log.Fatal(http.ListenAndServe(*addr, s.Handler()))
}
