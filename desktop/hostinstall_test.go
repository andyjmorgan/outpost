package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func waitPhase(t *testing.T, h *hostInstall, phase string) hostInstallStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var st hostInstallStatus
	for time.Now().Before(deadline) {
		st = h.status()
		if st.Phase == phase {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("phase is %q (%s), want %q", st.Phase, st.Error, phase)
	return st
}

func TestHostInstallShowsTheDeviceCodeThenInstalls(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "outpost-host")
	var mu sync.Mutex
	var cmds []string
	var opened []string
	release := make(chan struct{})
	seen := make(chan struct{})
	h := newHostInstall("https://outpost.example", func(context.Context, string) error { return nil },
		func(ctx context.Context, bin string, args []string, extra []string, onLine func(string)) error {
			mu.Lock()
			cmds = append(cmds, args[0])
			mu.Unlock()
			if args[0] != "enrol" {
				if bin != dest || len(extra) != 1 || extra[0] != "OUTPOST_CONTROL_PLANE=https://outpost.example" {
					t.Errorf("install ran as %s %v %v", bin, args, extra)
				}
				return nil
			}
			if extra[0] != "OUTPOST_INSTALLER=1" || args[1] != "--control-plane" || args[2] != "https://outpost.example" {
				t.Errorf("enrol ran as %v %v", args, extra)
			}
			onLine("To enrol this machine, open:")
			onLine("    https://AUTH.example/realms/outpost/device?user_code=ABCD-1234")
			onLine("and confirm the code:")
			onLine("    ABCD-1234")
			close(seen)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		}, func(u string) error {
			opened = append(opened, u)
			return nil
		})
	h.place = func() (string, error) { return dest, nil }

	if st := h.start("install"); st.Phase != "downloading" {
		t.Fatalf("start: %+v", st)
	}
	if st := h.start("install"); st.Phase != "downloading" && st.Phase != "approval" {
		t.Fatalf("a second start must not begin another install: %+v", st)
	}
	<-seen
	st := waitPhase(t, h, "approval")
	if st.UserCode != "ABCD-1234" {
		t.Fatalf("code: %+v", st)
	}
	if err := h.openBrowser(); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != "https://auth.example/realms/outpost/device?user_code=ABCD-1234" {
		t.Fatalf("opened %q", opened)
	}
	close(release)
	if ready := waitPhase(t, h, "ready"); ready.UserCode != "" || ready.Error != "" {
		t.Fatalf("ready: %+v", ready)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(cmds, ",") != "enrol,install" {
		t.Fatalf("commands: %v", cmds)
	}
}

func TestHostInstallCancelStopsEnrol(t *testing.T) {
	var cmds []string
	h := newHostInstall("https://outpost.example", func(context.Context, string) error { return nil },
		func(ctx context.Context, _ string, args []string, _ []string, onLine func(string)) error {
			cmds = append(cmds, args[0])
			onLine("https://auth.example/device")
			onLine("WXYZ-9876")
			<-ctx.Done()
			return ctx.Err()
		}, func(string) error { return nil })
	h.place = func() (string, error) { return filepath.Join(t.TempDir(), "outpost-host"), nil }
	h.start("install")
	waitPhase(t, h, "approval")
	if st := h.cancel(); st.Phase != "idle" {
		t.Fatalf("cancel: %+v", st)
	}
	time.Sleep(20 * time.Millisecond)
	if st := h.status(); st.Phase != "idle" || strings.Join(cmds, ",") != "enrol" {
		t.Fatalf("after cancel: %+v commands %v", st, cmds)
	}
}

func TestHostInstallAlreadySignedInSkipsTheCode(t *testing.T) {
	var cmds []string
	h := newHostInstall("https://outpost.example", func(context.Context, string) error { return nil },
		func(_ context.Context, _ string, args []string, _ []string, onLine func(string)) error {
			cmds = append(cmds, args[0])
			if args[0] == "enrol" {
				onLine("Already signed in; registering again.")
			}
			return nil
		}, nil)
	h.place = func() (string, error) { return filepath.Join(t.TempDir(), "outpost-host"), nil }
	h.start("install")
	st := waitPhase(t, h, "ready")
	if st.UserCode != "" || strings.Join(cmds, ",") != "enrol,install" {
		t.Fatalf("%+v commands %v", st, cmds)
	}
}

func TestHostInstallEnrolFailureDoesNotInstall(t *testing.T) {
	var cmds []string
	h := newHostInstall("https://outpost.example", func(context.Context, string) error { return nil },
		func(_ context.Context, _ string, args []string, _ []string, _ func(string)) error {
			cmds = append(cmds, args[0])
			return errors.New("registration with the control plane failed")
		}, nil)
	h.place = func() (string, error) { return filepath.Join(t.TempDir(), "outpost-host"), nil }
	h.start("install")
	st := waitPhase(t, h, "error")
	if st.Error != "registration with the control plane failed" || len(cmds) != 1 {
		t.Fatalf("%+v commands %v", st, cmds)
	}
}

func TestHostStartDoesNotEnrolWhenTheBinaryIsThere(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "outpost-host")
	if err := os.WriteFile(dest, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var fetched bool
	var cmds []string
	h := newHostInstall("https://outpost.example", func(context.Context, string) error {
		fetched = true
		return nil
	}, func(_ context.Context, _ string, args []string, _ []string, _ func(string)) error {
		cmds = append(cmds, args[0])
		return nil
	}, nil)
	h.place = func() (string, error) { return dest, nil }
	h.start("start")
	waitPhase(t, h, "ready")
	if fetched || strings.Join(cmds, ",") != "install" {
		t.Fatalf("fetched %v commands %v", fetched, cmds)
	}
}

func TestDownloadHostBinaryRefusesAnythingButTheProgram(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/ok":
			w.Write([]byte{0x7f, 'E', 'L', 'F', 1, 2, 3, 4})
		case "/download/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><html></html>"))
		case "/download/away":
			http.Redirect(w, r, "https://elsewhere.example/host", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	dir := t.TempDir()

	ok := filepath.Join(dir, "ok")
	if err := downloadHostBinary(context.Background(), u, upstream.URL+"/download/ok", ok); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(ok)
	if err != nil || string(got) != string([]byte{0x7f, 'E', 'L', 'F', 1, 2, 3, 4}) {
		t.Fatalf("saved %q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(ok)
		if err != nil || info.Mode()&0o111 == 0 {
			t.Fatalf("mode %v %v", info, err)
		}
	}

	page := filepath.Join(dir, "page")
	if err := downloadHostBinary(context.Background(), u, upstream.URL+"/download/page", page); err == nil || !strings.Contains(err.Error(), "not an Outpost host") {
		t.Fatalf("html: %v", err)
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Fatalf("html was saved: %v", err)
	}

	if err := downloadHostBinary(context.Background(), u, upstream.URL+"/download/away", filepath.Join(dir, "away")); err == nil || !strings.Contains(err.Error(), "left the Outpost server") {
		t.Fatalf("redirect: %v", err)
	}
	if err := downloadHostBinary(context.Background(), u, upstream.URL+"/download/missing", filepath.Join(dir, "missing")); err == nil || !strings.Contains(err.Error(), "answered 404") {
		t.Fatalf("404: %v", err)
	}
}

func TestLocalHostRouteNeedsTheWindow(t *testing.T) {
	s, sh, _ := newTest(t)
	if w := do(s, "GET", "/desktop/local-host", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("without the window: %d", w.Code)
	}
	if w := do(s, "POST", "/desktop/local-host", strings.NewReader(`{"action":"install"}`), nil); w.Code != http.StatusForbidden {
		t.Fatalf("post without the window: %d", w.Code)
	}
	w := do(s, "GET", "/desktop/local-host", nil, fromWindow)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"phase":"idle"}` {
		t.Fatalf("idle: %d %s", w.Code, w.Body.String())
	}
	if w := do(s, "POST", "/desktop/local-host", strings.NewReader(`{"action":"open"}`), fromWindow); w.Code != http.StatusConflict {
		t.Fatalf("open before a code: %d %s", w.Code, w.Body.String())
	}
	if w := do(s, "POST", "/desktop/local-host", strings.NewReader(`{"action":"nope"}`), fromWindow); w.Code != http.StatusBadRequest {
		t.Fatalf("bad action: %d", w.Code)
	}
	if len(sh.opened) != 0 {
		t.Fatalf("opened %v", sh.opened)
	}
}

func TestCleanHTTPS(t *testing.T) {
	good, ok := cleanHTTPS("https://AUTH.example/realms/outpost/device?user_code=ABCD-1234")
	if !ok || good != "https://auth.example/realms/outpost/device?user_code=ABCD-1234" {
		t.Fatalf("%q %v", good, ok)
	}
	for _, bad := range []string{"http://auth.example/device", "https://user:pw@auth.example/", "not a url", "https://auth.example/a b"} {
		if _, ok := cleanHTTPS(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}
