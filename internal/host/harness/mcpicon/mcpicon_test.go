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

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestPickPrefersAVectorThenTheBitmapNearest32(t *testing.T) {
	meta := `{"io.modelcontextprotocol/serverInfo":{"icons":[
		{"src":"https://x/16.png","mimeType":"image/png","sizes":["16x16"]},
		{"src":"https://x/64.png","mimeType":"image/png","sizes":["64x64"]},
		{"src":"http://x/plain.svg","mimeType":"image/svg+xml"}]}}`
	if got := Pick(json.RawMessage(meta)); got != (Icon{Light: "https://x/64.png"}) {
		t.Fatalf("without https vector: %q", got)
	}
	meta = strings.Replace(meta, "http://x/plain.svg", "https://x/icon.svg", 1)
	if got := Pick(json.RawMessage(meta)); got != (Icon{Light: "https://x/icon.svg"}) {
		t.Fatalf("with vector: %q", got)
	}
	if got := Pick(json.RawMessage(`{"other":1}`)); got != (Icon{}) {
		t.Fatalf("no icons: %q", got)
	}
}

func TestPickKeepsEachTheme(t *testing.T) {
	themed := `{"io.modelcontextprotocol/serverInfo":{"icons":[
		{"src":"https://x/light.svg","mimeType":"image/svg+xml","theme":"light"},
		{"src":"https://x/dark.svg","mimeType":"image/svg+xml","theme":"dark"}]}}`
	if got := Pick(json.RawMessage(themed)); got != (Icon{"https://x/light.svg", "https://x/dark.svg"}) {
		t.Fatalf("light and dark: %+v", got)
	}
	darkOnly := `{"io.modelcontextprotocol/serverInfo":{"icons":[{"src":"https://x/dark.svg","mimeType":"image/svg+xml","theme":"dark"}]}}`
	if got := Pick(json.RawMessage(darkOnly)); got != (Icon{Light: "https://x/dark.svg"}) {
		t.Fatalf("dark only: %+v", got)
	}
}

func TestFetchKeepsSmallImagesOnly(t *testing.T) {
	if raceDetector {
		t.Skip("races in the test itself: https://github.com/andyjmorgan/outpost/issues/533")
	}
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
	tr := iconClient.Transport.(*http.Transport)
	was, wasPublic := tr.TLSClientConfig, public
	t.Cleanup(func() { tr.TLSClientConfig, public, iconCache = was, wasPublic, sync.Map{} })
	iconCache = sync.Map{}
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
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
	want := Icon{Light: "data:image/png;base64,AA=="}
	meta := json.RawMessage(`{"io.modelcontextprotocol/serverInfo":{"icons":[{"src":"https://x/a.svg","mimeType":"image/svg+xml"}]}}`)
	if s.Known("obsidian") != (Icon{}) {
		t.Fatal("known before any result")
	}
	if got := s.Learn("obsidian", meta); got != (Icon{}) {
		t.Fatalf("the first sight waited for the fetch: %q", got)
	}
	for s.Known("obsidian") == (Icon{}) {
		time.Sleep(time.Millisecond)
	}
	for range 3 {
		if got := s.Learn("obsidian", meta); got != want {
			t.Fatalf("learn: %q", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times", calls.Load())
	}
}

func TestAttachLeavesTheIconOffABodyTooBigToKeep(t *testing.T) {
	small := map[string]any{"output": "ok"}
	Attach(small, Icon{"data:image/png;base64,AA==", "data:image/png;base64,AQ=="})
	if small["icon"] == nil || small["iconDark"] == nil {
		t.Fatal("a small body lost its icon")
	}
	if got := Detach(small); got != (Icon{"data:image/png;base64,AA==", "data:image/png;base64,AQ=="}) || len(small) != 1 {
		t.Fatalf("detach: %+v, left %v", got, small)
	}
	big := map[string]any{"output": strings.Repeat("x", session.MaxItemBody-10)}
	Attach(big, Icon{Light: "data:image/png;base64," + strings.Repeat("A", 100)})
	if big["icon"] != nil {
		t.Fatal("an icon pushed the body over the limit")
	}
}
