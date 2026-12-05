package peer_test

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/usersock"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// localTable is a machine serving clients on a socket, with no relay socket at all.
func localTable(t *testing.T) (*peer.Table, string) {
	t.Helper()
	static, _ := sc.GenerateKeypair()
	tbl := &peer.Table{HostID: "box1", Static: static, Store: &peer.Store{Dir: t.TempDir()}, Router: rpc.NewRouter(),
		Owner: "dev", Verifier: peer.DevVerifier{}, Info: func() wire.HostHelloParams { return wire.HostHelloParams{Hostname: "box"} }}
	path := filepath.Join(t.TempDir(), "client.sock")
	ln, err := usersock.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go tbl.ServeLocal(ctx, ln)
	return tbl, path
}

// localClient is a client's end of one local channel.
type localClient struct {
	t    *testing.T
	c    net.Conn
	sess *sc.Session
}

func (l *localClient) send(kind byte, payload []byte) {
	l.t.Helper()
	if err := usersock.WriteFrame(l.c, append([]byte{kind}, payload...)); err != nil {
		l.t.Fatal(err)
	}
}

func (l *localClient) recv() (byte, []byte) {
	l.t.Helper()
	l.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	f, err := usersock.ReadFrame(l.c)
	if err != nil || len(f) < 1 {
		l.t.Fatalf("reading a frame: %v", err)
	}
	return f[0], f[1:]
}

// dialLocal opens a channel under key with pattern. It returns the client, or the reason the
// machine closed the channel with.
func dialLocal(t *testing.T, tbl *peer.Table, path string, key noise.DHKey, pattern string, open map[string]any) (*localClient, string) {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	l := &localClient{t: t, c: c}
	clientID := sc.ClientID(key.Public)
	if open == nil {
		open = map[string]any{"v": 1, "clientId": clientID, "pattern": pattern}
	}
	o, _ := json.Marshal(open)
	l.send(sc.KindOpen, o)
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: pattern, Initiator: true, Static: key, PeerStatic: tbl.Static.Public,
		Prologue: sc.Prologue(pattern, tbl.HostID, clientID)})
	if err != nil {
		t.Fatal(err)
	}
	msg1, _, _, _ := hs.WriteMessage(nil, nil)
	l.send(sc.KindHandshake, msg1)
	kind, payload := l.recv()
	if kind == sc.KindClose {
		return nil, string(payload)
	}
	if kind != sc.KindHandshake {
		t.Fatalf("the handshake was answered with kind %d", kind)
	}
	_, cs1, cs2, err := hs.ReadMessage(nil, payload)
	if err != nil {
		t.Fatal(err)
	}
	l.sess = sc.NewSession(true, cs1, cs2)
	return l, ""
}

// call makes one request and returns its answer.
func (l *localClient) call(method string, params any) *wire.Message {
	l.t.Helper()
	msg, _, err := wire.NewRequest(method, params)
	if err != nil {
		l.t.Fatal(err)
	}
	data, _ := json.Marshal(msg)
	recs, err := l.sess.Seal(data)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, r := range recs {
		l.send(sc.KindTransport, r)
	}
	for {
		kind, payload := l.recv()
		if kind == sc.KindClose {
			l.t.Fatalf("%s: the channel closed: %s", method, payload)
		}
		raw, err := l.sess.Open(payload)
		if err != nil {
			l.t.Fatal(err)
		}
		if raw == nil {
			continue
		}
		var answer wire.Message
		if err := json.Unmarshal(raw, &answer); err != nil {
			l.t.Fatal(err)
		}
		if answer.Method == "" { // an answer, not a notification
			return &answer
		}
	}
}

// A client on this computer pairs and works over the socket as it would through the relay: a
// new key presents the owner's token, and is known from then on. No relay socket is involved.
func TestAClientPairsOverTheLocalSocket(t *testing.T) {
	tbl, path := localTable(t)
	key, _ := sc.GenerateKeypair()

	// A key the machine has never seen cannot use the paired pattern.
	if _, why := dialLocal(t, tbl, path, key, "KK", nil); why != sc.ReasonUnknownClient {
		t.Fatalf("an unknown key on KK: %q", why)
	}
	c, why := dialLocal(t, tbl, path, key, "IK", nil)
	if c == nil {
		t.Fatalf("IK was refused: %s", why)
	}
	if got := tbl.LocalClients(); got != 0 {
		t.Fatalf("%d local clients before the key is trusted", got)
	}
	// The development verifier takes the key's own nonce as its token.
	if a := c.call(wire.MethodAuthToken, wire.AuthTokenParams{IDToken: wire.Ptr(peer.KeyNonce(key.Public))}); a.Error != nil {
		t.Fatalf("auth.token: %+v", a.Error)
	}
	a := c.call(wire.MethodHostInfo, nil)
	var info wire.HostInfoResult
	if a.Error != nil || json.Unmarshal(a.Result, &info) != nil || info.HostID != "box1" || info.Host == nil || info.Host.Hostname != "box" {
		t.Fatalf("host.info: %+v %s", a.Error, a.Result)
	}
	if got := tbl.LocalClients(); got != 1 {
		t.Fatalf("%d local clients, want 1", got)
	}
	// The key is known now: the paired pattern works on a second connection.
	again, why := dialLocal(t, tbl, path, key, "KK", nil)
	if again == nil {
		t.Fatalf("KK with a known key was refused: %s", why)
	}
	if a := again.call(wire.MethodHostInfo, nil); a.Error != nil {
		t.Fatalf("host.info on the second channel: %+v", a.Error)
	}
	// Forgetting the key closes its local channels, as it does the relay's.
	if err := tbl.Revoke(sc.ClientID(key.Public)); err != nil {
		t.Fatal(err)
	}
	if kind, payload := again.recv(); kind != sc.KindClose || string(payload) != sc.ReasonRevoked {
		t.Fatalf("after revoking: kind %d %q", kind, payload)
	}
}

// Opening the socket proves nothing: a key with a wrong token is refused, and a client cannot
// claim to be another of the owner's machines, which only the relay may say.
func TestTheLocalSocketTrustsNoOne(t *testing.T) {
	tbl, path := localTable(t)
	key, _ := sc.GenerateKeypair()
	c, why := dialLocal(t, tbl, path, key, "IK", nil)
	if c == nil {
		t.Fatalf("IK was refused: %s", why)
	}
	if a := c.call(wire.MethodAuthToken, wire.AuthTokenParams{IDToken: wire.Ptr("someone-else's")}); a.Error == nil {
		t.Fatal("a token for another key was accepted")
	}
	if kind, payload := c.recv(); kind != sc.KindClose || string(payload) != sc.ReasonNotTrusted {
		t.Fatalf("after a bad token: kind %d %q", kind, payload)
	}
	if _, why := dialLocal(t, tbl, path, key, "IK", map[string]any{"v": 1, "sibling": "box2", "pattern": "IK"}); why != sc.ReasonProtocolError {
		t.Fatalf("a local client naming itself a sibling: %q", why)
	}
}

// notify sends one notification.
func (l *localClient) notify(method string, params any) {
	l.t.Helper()
	raw, _ := json.Marshal(params)
	data, _ := json.Marshal(wire.Message{JSONRPC: wire.Version, Method: method, Params: raw})
	recs, err := l.sess.Seal(data)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, r := range recs {
		l.send(sc.KindTransport, r)
	}
}

// An app is in use while one of the owner's clients has a channel open and has not said its
// person is away. The machine is told each time that may have changed, so it can tell the relay.
func TestAnAppIsInUseUntilItSaysItIsAway(t *testing.T) {
	tbl, path := localTable(t)
	changes := make(chan struct{}, 16)
	tbl.OnPresence = func() { changes <- struct{}{} }
	wait := func(what string, want bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); tbl.AppInUse() != want; {
			select {
			case <-changes:
			case <-time.After(time.Until(deadline)):
				t.Fatalf("%s: in use is %v", what, !want)
			}
		}
	}
	key, _ := sc.GenerateKeypair()
	c, why := dialLocal(t, tbl, path, key, "IK", nil)
	if c == nil {
		t.Fatalf("IK was refused: %s", why)
	}
	if tbl.AppInUse() {
		t.Fatal("a key the machine does not trust counts as an app in use")
	}
	if a := c.call(wire.MethodAuthToken, wire.AuthTokenParams{IDToken: wire.Ptr(peer.KeyNonce(key.Public))}); a.Error != nil {
		t.Fatalf("auth.token: %+v", a.Error)
	}
	wait("once trusted", true)
	c.notify(wire.MethodClientPresence, wire.ClientPresenceParams{Active: false})
	wait("after saying away", false)
	// A second window that is being used counts, whatever the first says.
	other, why := dialLocal(t, tbl, path, key, "KK", nil)
	if other == nil {
		t.Fatalf("KK was refused: %s", why)
	}
	wait("with a second window open", true)
	other.c.Close()
	wait("after the second window closed", false)
	c.notify(wire.MethodClientPresence, wire.ClientPresenceParams{Active: true})
	wait("after coming back", true)
	c.c.Close()
	wait("after the app closed", false)
}
