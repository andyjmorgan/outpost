//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// An OAuth-shaped CLI: opens a login URL through $BROWSER whose redirect_uri is its own loopback
// listener, then waits for /cb?code=… and prints whether the code arrived.
const oauthStub = `
import http.server, os, socket, subprocess, sys, urllib.parse
srv = http.server.HTTPServer(("127.0.0.1", 0), http.server.BaseHTTPRequestHandler)
port = srv.server_address[1]
got = {}
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        q = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
        got["code"] = q.get("code", [""])[0]
        self.send_response(200); self.end_headers(); self.wfile.write(b"Signed in. You can close this tab.")
    def log_message(self, *a): pass
srv.RequestHandlerClass = H
url = "https://example.com/authorize?redirect_uri=http://localhost:%d/cb&state=x" % port
rc = subprocess.call([os.environ["BROWSER"], url])
print("browser exit", rc, flush=True)
srv.timeout = 20
srv.handle_request()
print("received code" if got.get("code") == "c0de" else "no code", flush=True)
`

func buildAgent(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "outpost-host")
	cmd := exec.Command("go", "build", "-o", bin, "../../../cmd/outpost-host")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// The whole agent side of a login link: a child's $BROWSER runs the real binary's open-url mode,
// the agent sends host.openUrl up the socket, and http.loopbackGet delivers the pasted callback to
// the CLI waiting on the machine; another port is refused.
func TestLoginLinkEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	bin := buildAgent(t)
	home := t.TempDir()
	shim, err := os.MkdirTemp("", "dws")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(shim) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	hub := hubtest.New()
	defer hub.Close()
	env := sealedEnv(t, home)
	a := agent.New(agent.Options{DeviceID: "dev-test", Version: "test", Home: home, OpenURLDir: shim, Binary: bin,
		Env: func() []string { return append([]string(nil), env...) }})
	defer a.Shutdown(2 * time.Second)
	if a.OpenURL == nil {
		t.Fatal("login links did not start")
	}
	client := conn.New(conn.Config{URL: hub.URL, DeviceID: "dev-test", Router: a.Router, Hello: a.Hello,
		Backoff: []time.Duration{50 * time.Millisecond}, Logf: t.Logf})
	a.SetNotifier(client.Notify)
	go func() { _ = client.Run(ctx) }()
	host, err := hub.Next(ctx)
	must(t, err)
	hello, err := host.WaitHello(ctx)
	must(t, err)
	if !contains(hello.Capabilities, wire.MethodHttpLoopbackGet) {
		t.Fatalf("http.loopbackGet not in capabilities: %v", hello.Capabilities)
	}

	stub := filepath.Join(home, "stub.py")
	must(t, os.WriteFile(stub, []byte(oauthStub), 0o600))
	var res wire.ProcessSpawnResult
	must(t, host.Call(ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{ID: "stub", Argv: []string{"python3", stub}}, &res))
	out := host.Chan(*res.Channels.Stdout)

	msg, err := host.Notification(ctx, wire.MethodHostOpenUrl)
	must(t, err)
	var link wire.HostOpenURLParams
	must(t, json.Unmarshal(msg.Params, &link))
	port := wire.Val(link.RedirectPort, 0)
	if port == 0 || wire.Val(link.RedirectPath, "") != "/cb" || wire.Val(link.SessionHint, "") != "process:stub" || link.Source != "BROWSER" {
		t.Fatalf("host.openUrl: %+v", link)
	}
	if _, err := out.WaitFor(ctx, "browser exit 0\n"); err != nil {
		t.Fatal(err)
	}

	// Another port is refused, and so is a path that names a host.
	err = host.Call(ctx, wire.MethodHttpLoopbackGet, wire.HTTPLoopbackGetParams{Port: port + 1, PathAndQuery: "/cb?code=c0de"}, nil)
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("wrong port: %v", err)
	}
	err = host.Call(ctx, wire.MethodHttpLoopbackGet, wire.HTTPLoopbackGetParams{Port: port, PathAndQuery: "//evil.example/cb"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeBadParams {
		t.Fatalf("host in path: %v", err)
	}

	var got wire.HTTPLoopbackGetResult
	must(t, host.Call(ctx, wire.MethodHttpLoopbackGet, wire.HTTPLoopbackGetParams{Port: port, PathAndQuery: "/cb?code=c0de&state=x"}, &got))
	if got.Status != 200 || !strings.Contains(got.Body, "Signed in") {
		t.Fatalf("replay: %+v", got)
	}
	if _, err := out.WaitFor(ctx, "received code\n"); err != nil {
		st := out.State()
		t.Fatalf("stub output %q: %v", fmt.Sprint(string(st.Data)), err)
	}

	// The stub's token dies with it.
	deadline := time.Now().Add(10 * time.Second)
	for a.OpenURL.Active() != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if a.OpenURL.Active() != 0 {
		t.Fatalf("%d login-link tokens outlived their processes", a.OpenURL.Active())
	}

	// The helper run by a process the agent did not spawn (this test) is refused, and nothing goes up.
	outsider := exec.Command(bin, "open-url", "https://example.com/authorize?redirect_uri=http://localhost:1/cb")
	outsider.Env = append(os.Environ(), "OUTPOST_HOST_OPENURL_SOCKET="+a.OpenURL.SocketPath(), "OUTPOST_OPEN_URL_TOKEN=forged")
	if text, err := outsider.CombinedOutput(); err == nil || !strings.Contains(string(text), "not started by a session the agent spawned") {
		t.Fatalf("an outsider was not refused: %v %s", err, text)
	}
	quiet, qcancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer qcancel()
	if msg, err := host.Notification(quiet, wire.MethodHostOpenUrl); err == nil {
		t.Fatalf("a refused link went upstream: %s", msg.Params)
	}
}
