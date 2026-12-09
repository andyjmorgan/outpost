// Package webapp serves the built web client for outpost-web, which runs it apart from the
// server (AGENTS.md "Deploying the web client").
package webapp

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// ServerPath reports whether the Outpost server answers this path rather than the web client:
// what the tunnel in front of dash.agentoutpost.app routes to the server (AGENTS.md "Deploying the web client").
// web/vite.config.ts proxies the same paths in development.
func ServerPath(p string) bool {
	return strings.HasPrefix(p, "/api/") || p == "/install.sh" || p == "/install.ps1" || strings.HasPrefix(p, "/download/")
}

// Handler serves the built web client from the directory dir. See HandlerFS.
func Handler(dir string) http.Handler { return HandlerFS(os.DirFS(dir), nil) }

// HandlerFS serves the built web client from fsys: real files as they are, and index.html for
// every other path so the client's own routes survive a reload. When markIndex is set, it
// rewrites index.html before it is sent (the desktop app marks the page as its own).
//
// The client holds the keys that decrypt everything, so the page is locked down: scripts from
// this origin only (and the one inline theme script, by its hash), connections to this origin
// only, no framing, no referrer. Sign-in navigates to the identity provider; the page never
// fetches from it.
//
// Files under /assets/ are named by their content hash, so they are cached for good. index.html
// is revalidated on every load, so a reload always picks up the newest build. A miss is never
// cached: during a rollout one replica can be a build behind another, and a 404 that the edge
// kept would outlive it.
func HandlerFS(fsys fs.FS, markIndex func([]byte) []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		SecurityHeaders(h)
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(fsys, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					h.Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, fsys, name)
				return
			}
		}
		if strings.HasPrefix(name, "api/") || strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(fsys, "index.html")
		if err != nil {
			h.Set("Cache-Control", "no-store")
			http.Error(w, "no web client here", http.StatusNotFound)
			return
		}
		if markIndex != nil {
			index = markIndex(index)
		}
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

// SecurityHeaders sets the headers every response of the web client carries. The desktop app
// (desktop/) serves the same client and sets the same ones.
func SecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'sha256-"+themeScriptHash+"'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
}
