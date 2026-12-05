// Package webapp serves the built web client for outpost-web, which runs it apart from the
// server (docs/web-deploy.md).
package webapp

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Handler serves the built web client from dir: real files as they are, and index.html for
// every other path so the client's own routes survive a reload.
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
func Handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		SecurityHeaders(h)
		clean := filepath.Clean("/" + r.URL.Path)
		if info, err := os.Stat(filepath.Join(dir, clean)); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "/assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(clean, "/api/") || strings.HasPrefix(clean, "/assets/") {
			h.Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		h.Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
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
