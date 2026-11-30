package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// WebApp serves the built web client from dir: real files as they are, and index.html for
// every other path so the client's own routes survive a reload.
//
// The client holds the keys that decrypt everything, so the page is locked down: scripts and
// styles from this origin only, connections to this origin and the sign-in issuer only, no
// framing, no referrer.
func WebApp(dir string, issuer string) http.Handler {
	connect := "'self'"
	if u, err := url.Parse(issuer); err == nil && u.Host != "" {
		// The sign-in itself: the client talks to the identity provider's token endpoint.
		connect += " " + u.Scheme + "://" + u.Host
	}
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'sha256-"+themeScriptHash+"'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src "+connect+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		clean := filepath.Clean("/" + r.URL.Path)
		if info, err := os.Stat(filepath.Join(dir, clean)); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "/assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(clean, "/api/") || strings.HasPrefix(clean, "/assets/") {
			http.NotFound(w, r)
			return
		}
		h.Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}
