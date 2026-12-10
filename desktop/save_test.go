package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The page saves a downloaded file through the app: only from the window, only where the
// person chose, and only a name, never a path, is suggested.
func TestSaveWritesWhereThePersonChose(t *testing.T) {
	s, sh, _ := newTest(t)
	dir := t.TempDir()
	sh.saveTo = filepath.Join(dir, "chosen.txt")
	w := do(s, "POST", "/desktop/save?name=../../etc/passwd", strings.NewReader("hello"), fromWindow)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":true`) {
		t.Fatalf("save: %d %q", w.Code, w.Body.String())
	}
	if got, _ := os.ReadFile(sh.saveTo); string(got) != "hello" {
		t.Fatalf("saved %q", got)
	}
	if len(sh.saveAsked) != 1 || sh.saveAsked[0] != "passwd" {
		t.Fatalf("suggested %q", sh.saveAsked)
	}

	// Cancelled: nothing written.
	sh.saveTo = ""
	if w := do(s, "POST", "/desktop/save?name=a.txt", strings.NewReader("x"), fromWindow); w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":false`) {
		t.Fatalf("cancelled: %d %q", w.Code, w.Body.String())
	}

	// Not from the window, or not a POST: refused before any dialog.
	asked := len(sh.saveAsked)
	if w := do(s, "POST", "/desktop/save?name=a.txt", strings.NewReader("x"), map[string]string{"X-Outpost-Desktop": "1"}); w.Code != 403 {
		t.Fatalf("without the key: %d", w.Code)
	}
	if w := do(s, "POST", "/desktop/save?name=a.txt", strings.NewReader("x"), map[string]string{"X-Outpost-Desktop": "1", "Origin": "https://evil.example", "Cookie": keyCookie + "=" + testKey}); w.Code != 403 {
		t.Fatalf("from another origin: %d", w.Code)
	}
	if w := do(s, "GET", "/desktop/save?name=a.txt", nil, fromWindow); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	if len(sh.saveAsked) != asked {
		t.Fatal("a refused request showed the dialog")
	}
}

func TestSaveName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf":   "report.pdf",
		"a/b/c.txt":    "c.txt",
		`C:\x\y.txt`:   "y.txt",
		"":             "download",
		"..":           "download",
		"a\x00b:c?.md": "a-b-c-.md",
	} {
		if got := saveName(in); got != want {
			t.Errorf("saveName(%q) = %q, want %q", in, got, want)
		}
	}
}
