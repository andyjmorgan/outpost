package mcpicon

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPickPrefersAVectorThenTheBitmapNearest32(t *testing.T) {
	meta := `{"io.modelcontextprotocol/serverInfo":{"icons":[
		{"src":"https://x/16.png","mimeType":"image/png","sizes":["16x16"]},
		{"src":"https://x/64.png","mimeType":"image/png","sizes":["64x64"]},
		{"src":"http://x/plain.svg","mimeType":"image/svg+xml"}]}}`
	if got := Pick(json.RawMessage(meta)); got != "https://x/64.png" {
		t.Fatalf("without https vector: %q", got)
	}
	meta = strings.Replace(meta, "http://x/plain.svg", "https://x/icon.svg", 1)
	if got := Pick(json.RawMessage(meta)); got != "https://x/icon.svg" {
		t.Fatalf("with vector: %q", got)
	}
	if got := Pick(json.RawMessage(`{"other":1}`)); got != "" {
		t.Fatalf("no icons: %q", got)
	}
}

func TestFetchKeepsSmallImagesOnly(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.svg":
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			_, _ = w.Write([]byte("<svg/>"))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html/>"))
		case "/huge.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(make([]byte, iconMax+1))
		}
	}))
	defer srv.Close()
	iconClient.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	if got := Fetch(srv.URL + "/ok.svg"); got != "" {
		t.Fatalf("a loopback address was fetched: %q", got)
	}
	iconCache = sync.Map{}
	public = func(net.IP) bool { return true }
	if got := Fetch(srv.URL + "/ok.svg"); got != "data:image/svg+xml;base64,PHN2Zy8+" {
		t.Fatalf("svg: %q", got)
	}
	for _, p := range []string{"/page", "/huge.png", "/missing.png"} {
		if got := Fetch(srv.URL + p); got != "" {
			t.Fatalf("%s: %q", p, got)
		}
	}
	if got := Fetch(strings.Replace(srv.URL, "https", "http", 1) + "/ok.svg"); got != "" {
		t.Fatalf("plain http: %q", got)
	}
}

func TestServersFetchOncePerServer(t *testing.T) {
	var calls atomic.Int32
	s := Servers{Fetch: func(src string) string { calls.Add(1); return "data:image/png;base64,AA==" }}
	meta := json.RawMessage(`{"io.modelcontextprotocol/serverInfo":{"icons":[{"src":"https://x/a.svg","mimeType":"image/svg+xml"}]}}`)
	if s.Known("obsidian") != "" {
		t.Fatal("known before any result")
	}
	if got := s.Learn("obsidian", meta); got != "" {
		t.Fatalf("the first sight waited for the fetch: %q", got)
	}
	for s.Known("obsidian") == "" {
		time.Sleep(time.Millisecond)
	}
	for range 3 {
		if got := s.Learn("obsidian", meta); got != "data:image/png;base64,AA==" {
			t.Fatalf("learn: %q", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times", calls.Load())
	}
}
