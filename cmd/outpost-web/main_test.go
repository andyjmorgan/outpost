package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>index"), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "main-abc123.js"), []byte("js"), 0o644)
	h := handler(dir)

	for _, c := range []struct {
		path, body, cache string
		code              int
	}{
		{"/", "index", "no-cache", 200},
		{"/machines/abc", "index", "no-cache", 200},
		{"/assets/main-abc123.js", "js", "public, max-age=31536000, immutable", 200},
		// A chunk this build does not have: never index.html, never cached.
		{"/assets/gone-xyz.js", "", "no-store", 404},
		// The server's paths, should they reach this process.
		{"/api/v1/config", "", "no-store", 404},
		{"/api/v2/clients/connect", "", "no-store", 404},
		{"/healthz", "", "no-store", 404},
		{"/install.sh", "", "no-store", 404},
		{"/install.ps1", "", "no-store", 404},
		{"/download/outpost-host-linux-amd64", "", "no-store", 404},
		{"/livez", "ok", "", 200},
		{"/readyz", "ok", "", 200},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) || rec.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s: got %d %q cache %q, want %d %q cache %q", c.path, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"), c.code, c.body, c.cache)
		}
		if c.path != "/livez" && c.path != "/readyz" && c.code == 200 && rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no Content-Security-Policy", c.path)
		}
	}
}

func TestNotReadyWithoutClient(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(t.TempDir()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz without index.html: %d", rec.Code)
	}
}
