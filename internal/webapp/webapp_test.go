package webapp

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestThemeScriptHash(t *testing.T) {
	html, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindSubmatch(html)
	if m == nil {
		t.Fatal("no inline script in web/index.html")
	}
	sum := sha256.Sum256(m[1])
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != themeScriptHash {
		t.Fatalf("the inline theme script changed: set themeScriptHash to %q", got)
	}
}

// The preview frame shows HTML an agent wrote. It must come sandboxed and framable by the client
// only, and nothing else may get its looser policy.
func TestThePreviewFrameIsSandboxedAndNothingElseIs(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html>client")},
		PreviewFrame:        {Data: []byte("<!doctype html>frame")},
		"assets/app-1.js":   {Data: []byte("1")},
		"brand/outpost.svg": {Data: []byte("<svg/>")},
	}
	h := HandlerFS(fsys, nil)
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		return w
	}

	frame := get("/" + PreviewFrame)
	csp := frame.Header().Get("Content-Security-Policy")
	if frame.Code != http.StatusOK || !strings.Contains(frame.Body.String(), "frame") {
		t.Fatalf("the frame: %d %q", frame.Code, frame.Body.String())
	}
	if !strings.HasPrefix(csp, "sandbox allow-scripts;") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("the frame is not sandboxed apart from this origin: %q", csp)
	}
	for _, want := range []string{"default-src 'none'", "connect-src 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("the frame's policy lacks %q: %q", want, csp)
		}
	}
	if got := frame.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q", got)
	}

	for _, p := range []string{"/", "/activity", "/assets/app-1.js", "/brand/outpost.svg", "/preview-frame.html/x", "/Preview-Frame.html"} {
		w := get(p)
		csp := w.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "sandbox") || !strings.Contains(csp, "frame-ancestors 'none'") || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s got the wrong policy: %q", p, csp)
		}
	}
}

// Without the file (an older build's assets) the path is the client's like any other.
func TestWithoutThePreviewFrameItsPathIsTheClients(t *testing.T) {
	h := HandlerFS(fstest.MapFS{"index.html": {Data: []byte("client")}}, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+PreviewFrame, nil))
	if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "sandbox") || w.Body.String() != "client" {
		t.Fatalf("%q %q", csp, w.Body.String())
	}
}
