package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/usersock"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// bridgeTest serves the app's loopback server at a real address, beside a stand-in for the
// agent's socket that answers each frame with "got:" and the frame.
func bridgeTest(t *testing.T) (app *server, origin, socket string) {
	t.Helper()
	socket = filepath.Join(testdir.New(t), "client.sock")
	ln, err := usersock.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					f, err := usersock.ReadFrame(c)
					if err != nil {
						return
					}
					if bytes.Equal(f, []byte("hang up")) {
						return
					}
					if usersock.WriteFrame(c, append([]byte("got:"), f...)) != nil {
						return
					}
				}
			}(c)
		}
	}()
	s, _, _ := newTest(t)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	s.origin = ts.URL
	return s, ts.URL, socket
}

// dialBridge opens the window's socket to the agent, from the origin `from` and with the
// launch key `key`, each left out when empty.
func dialBridge(ctx context.Context, origin, from, key string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	if from != "" {
		h.Set("Origin", from)
	}
	if key != "" {
		h.Set("Cookie", keyCookie+"="+key)
	}
	return websocket.Dial(ctx, "ws"+origin[len("http"):]+"/desktop/host", &websocket.DialOptions{HTTPHeader: h})
}

// The window's socket reaches the agent's: each message one frame, both ways, and the socket
// closes when the agent hangs up.
func TestTheHostBridgePassesFramesBothWays(t *testing.T) {
	app, origin, socket := bridgeTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Without a running agent there is nothing to reach.
	if _, res, err := dialBridge(ctx, origin, origin, testKey); err == nil || res == nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("with no agent: %v %v", err, res)
	}
	// newTest's self has a host with no socket: give it one.
	setSocket(app, socket)

	ws, _, err := dialBridge(ctx, origin, origin, testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(usersock.MaxFrame) // a record is bigger than this client's default limit
	for _, msg := range [][]byte{{1, 'o', 'p', 'e', 'n'}, bytes.Repeat([]byte{7}, 60_000)} {
		if err := ws.Write(ctx, websocket.MessageBinary, msg); err != nil {
			t.Fatal(err)
		}
		kind, got, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || !bytes.Equal(got, append([]byte("got:"), msg...)) {
			t.Fatalf("answer to %d bytes: kind %v, %d bytes, %v", len(msg), kind, len(got), err)
		}
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("hang up")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("after the agent hung up: %v", err)
	}
}

// A page elsewhere cannot use the bridge: a socket from another origin, or from none, is refused.
func TestTheHostBridgeNeedsThisOrigin(t *testing.T) {
	app, origin, socket := bridgeTest(t)
	setSocket(app, socket)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, from := range []string{"https://evil.example", ""} {
		if _, res, err := dialBridge(ctx, origin, from, testKey); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: %v %v", from, err, res)
		}
	}
}

// Another program on the computer can claim any origin, and run as any account. The agent's
// socket is the user's alone, so the bridge to it needs the launch key only the window holds.
func TestTheHostBridgeNeedsTheLaunchKey(t *testing.T) {
	app, origin, socket := bridgeTest(t)
	setSocket(app, socket)
	withSocket, reached := app.self, make(chan struct{}, 1)
	app.self = func() desktopSelf {
		select {
		case reached <- struct{}{}:
		default:
		}
		return withSocket()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, key := range []string{"", "0000", testKey + "0", testKey[:len(testKey)-1]} {
		if _, res, err := dialBridge(ctx, origin, origin, key); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
			t.Errorf("key %q: %v %v", key, err, res)
		}
	}
	select {
	case <-reached:
		t.Fatal("a socket without the launch key got as far as looking for the agent")
	default:
	}
	ws, _, err := dialBridge(ctx, origin, origin, testKey)
	if err != nil {
		t.Fatalf("with the launch key: %v", err)
	}
	ws.CloseNow()
}

func setSocket(s *server, socket string) {
	s.self = func() desktopSelf {
		return desktopSelf{Version: "test", Host: &localHost{DeviceID: "dev_1", Running: true, HostKey: "00", socket: socket}}
	}
}
