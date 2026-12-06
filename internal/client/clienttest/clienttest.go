// Package clienttest is a stand-in for the relay and one machine, for tests of what a client
// does with a machine that misbehaves: it issues a ticket, takes the socket, completes the
// handshake as the machine and then says whatever the test has it say.
package clienttest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"
	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// HostID is the machine's id.
const HostID = "box"

// Machine is the machine's end of one client's channel.
type Machine struct {
	t    testing.TB
	ws   *websocket.Conn
	sess *sc.Session
}

// Serve starts the stand-in and returns its address and the machine's key. serve runs once
// for each client that connects, after the handshake; the channel ends when it returns.
// clientKey is the client's static public key, which a KK handshake needs (nil for IK).
func Serve(t testing.TB, clientKey []byte, serve func(*Machine)) (url string, hostKey noise.DHKey) {
	t.Helper()
	hostKey, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/ws-ticket", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"ticket":"t"}`))
	})
	mux.HandleFunc("GET /api/v1/clients/connect", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(1 << 20)
		ctx := r.Context()
		_, first, err := ws.Read(ctx)
		if err != nil || len(first) < 1 || first[0] != sc.KindOpen {
			return
		}
		var open struct{ ClientID, Pattern string }
		_ = json.Unmarshal(first[1:], &open)
		_, msg1, err := ws.Read(ctx)
		if err != nil || len(msg1) < 1 || msg1[0] != sc.KindHandshake {
			return
		}
		hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: open.Pattern, Static: hostKey, PeerStatic: clientKey,
			Prologue: sc.Prologue(open.Pattern, HostID, open.ClientID)})
		if err != nil {
			t.Error(err)
			return
		}
		if _, _, _, err := hs.ReadMessage(nil, msg1[1:]); err != nil {
			t.Error(err)
			return
		}
		msg2, cs1, cs2, err := hs.WriteMessage(nil, nil)
		if err != nil {
			t.Error(err)
			return
		}
		if ws.Write(ctx, websocket.MessageBinary, append([]byte{sc.KindHandshake}, msg2...)) != nil {
			return
		}
		serve(&Machine{t: t, ws: ws, sess: sc.NewSession(false, cs1, cs2)})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, hostKey
}

// Send sends the client one message. It reports false once the client has gone.
func (m *Machine) Send(msg *wire.Message) bool {
	data, err := json.Marshal(msg)
	if err != nil {
		m.t.Error(err)
		return false
	}
	recs, err := m.sess.Seal(data)
	if err != nil {
		m.t.Error(err)
		return false
	}
	for _, r := range recs {
		if m.ws.Write(context.Background(), websocket.MessageBinary, append([]byte{sc.KindTransport}, r...)) != nil {
			return false
		}
	}
	return true
}

// Notify sends the client a notification.
func (m *Machine) Notify(method string, params any) bool {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		m.t.Error(err)
		return false
	}
	return m.Send(msg)
}

// Next is the client's next message, or nil once it has gone.
func (m *Machine) Next() *wire.Message {
	for {
		_, data, err := m.ws.Read(context.Background())
		if err != nil || len(data) < 1 || data[0] != sc.KindTransport {
			return nil
		}
		raw, err := m.sess.Open(data[1:])
		if err != nil {
			return nil
		}
		if raw == nil {
			continue
		}
		var msg wire.Message
		if json.Unmarshal(raw, &msg) != nil {
			return nil
		}
		return &msg
	}
}

// NextCall is the client's next request, skipping its notifications (stream acks).
func (m *Machine) NextCall() *wire.Message {
	for {
		msg := m.Next()
		if msg == nil || msg.IsRequest() {
			return msg
		}
	}
}

// Answer answers a request with result.
func (m *Machine) Answer(req *wire.Message, result any) bool {
	res, err := wire.NewResult(req.ID, result)
	if err != nil {
		m.t.Error(err)
		return false
	}
	return m.Send(res)
}
