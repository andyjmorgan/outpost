package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/usersock"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// TestLiveHostBridge checks a running app against the host agent beside it:
//
//	OUTPOST_DESKTOP_LIVE=1 OUTPOST_DESKTOP_KEY=<the same 32 or more characters> go test -run TestLiveHostBridge -v .
//
// The app must have been started with the same OUTPOST_DESKTOP_KEY: the bridge asks for the
// launch key, which otherwise only the app's window holds.
//
// It opens the window's path to the agent (/desktop/host) and makes the first handshake under a
// throwaway key. The agent answering it proves the whole path, and that the key the app read
// from disk is the agent's: the handshake fails against any other. The key is never trusted (it
// presents no token), so nothing on the machine changes.
func TestLiveHostBridge(t *testing.T) {
	if os.Getenv("OUTPOST_DESKTOP_LIVE") == "" {
		t.Skip("set OUTPOST_DESKTOP_LIVE=1 and OUTPOST_DESKTOP_KEY with the app (started with the same key) and the host agent running")
	}
	self := readSelf()
	if self.Host == nil || self.Host.HostKey == "" {
		t.Fatalf("no running agent that takes clients on this computer: %+v", self.Host)
	}
	hostKey, err := hex.DecodeString(self.Host.HostKey)
	if err != nil {
		t.Fatal(err)
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", loopbackPort)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws, _, err := dialBridge(ctx, origin, origin, os.Getenv("OUTPOST_DESKTOP_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(usersock.MaxFrame)

	key, _ := sc.GenerateKeypair()
	clientID := sc.ClientID(key.Public)
	open, _ := json.Marshal(map[string]any{"v": 1, "clientId": clientID, "pattern": "IK"})
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: "IK", Initiator: true, Static: key, PeerStatic: hostKey,
		Prologue: sc.Prologue("IK", self.Host.DeviceID, clientID)})
	if err != nil {
		t.Fatal(err)
	}
	msg1, _, _, _ := hs.WriteMessage(nil, nil)
	for _, f := range [][]byte{append([]byte{sc.KindOpen}, open...), append([]byte{sc.KindHandshake}, msg1...)} {
		if err := ws.Write(ctx, websocket.MessageBinary, f); err != nil {
			t.Fatal(err)
		}
	}
	_, reply, err := ws.Read(ctx)
	if err != nil || len(reply) < 1 {
		t.Fatalf("no answer from the agent: %v", err)
	}
	if reply[0] != sc.KindHandshake {
		t.Fatalf("the agent answered kind %d: %q", reply[0], reply[1:])
	}
	if _, cs1, _, err := hs.ReadMessage(nil, reply[1:]); err != nil || cs1 == nil {
		t.Fatalf("the handshake did not finish: the key on disk is not the agent's? %v", err)
	}
	t.Logf("handshake with %s (%s) finished over /desktop/host", self.Host.Name, self.Host.DeviceID)
}
