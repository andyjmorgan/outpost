// Package clienttest is a stand-in for the relay and one machine, for tests of what a client
// does with a machine that misbehaves: it issues a ticket, takes the client's socket (API v2,
// docs/contract.md section 14), says relay.hello, takes the dial, completes the handshake as the machine
// on that channel and then says whatever the test has it say.
package clienttest

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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
	ch   uint32
	sess *sc.Session
}

// Relay says how the stand-in relay behaves before the machine is reached. The zero value
// reaches it on every socket.
type Relay struct {
	// Refuse is asked on each socket, counted from 1, for the reason to refuse its dial with:
	// empty reaches the machine.
	Refuse func(socket int) string
	// Sockets counts the sockets the client opened.
	Sockets atomic.Int64
}

// Serve starts the stand-in and returns its address and the machine's key. serve runs once
// for each client that connects, after the handshake; the channel ends when it returns.
// clientKey is the client's static public key, which a KK handshake needs (nil for IK).
func Serve(t testing.TB, clientKey []byte, serve func(*Machine)) (url string, hostKey noise.DHKey) {
	return ServeRelay(t, clientKey, &Relay{}, serve)
}

// ServeRelay is Serve with a relay that behaves as r says.
func ServeRelay(t testing.TB, clientKey []byte, r *Relay, serve func(*Machine)) (url string, hostKey noise.DHKey) {
	t.Helper()
	hostKey, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/ws-ticket", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"ticket":"t"}`))
	})
	mux.HandleFunc("GET /api/v2/clients/connect", func(w http.ResponseWriter, req *http.Request) {
		n := int(r.Sockets.Add(1))
		ws, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(1<<20 + 4)
		ctx := req.Context()
		if ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","method":"relay.hello","params":{"protocol":1,"maxChannels":64}}`)) != nil {
			return
		}
		m := &Machine{t: t, ws: ws}
		ch, kind, payload, ok := m.read(ctx)
		if !ok || kind != sc.KindDial {
			return
		}
		var dial struct{ Host string }
		if json.Unmarshal(payload, &dial) != nil || dial.Host != HostID {
			t.Errorf("the client dialled %q", payload)
			return
		}
		m.ch = ch
		if r.Refuse != nil {
			if reason := r.Refuse(n); reason != "" {
				m.write(sc.KindClose, []byte(reason))
				// The client may still send what it sent with the dial; it is late for the
				// channel, and the socket stays open until the client lets it go.
				for {
					if _, _, _, ok := m.read(ctx); !ok {
						return
					}
				}
			}
		}
		_, kind, first, ok := m.read(ctx)
		if !ok || kind != sc.KindOpen {
			return
		}
		var open struct{ ClientID, Pattern string }
		_ = json.Unmarshal(first, &open)
		_, kind, msg1, ok := m.read(ctx)
		if !ok || kind != sc.KindHandshake {
			return
		}
		hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: open.Pattern, Static: hostKey, PeerStatic: clientKey,
			Prologue: sc.Prologue(open.Pattern, HostID, open.ClientID)})
		if err != nil {
			t.Error(err)
			return
		}
		if _, _, _, err := hs.ReadMessage(nil, msg1); err != nil {
			t.Error(err)
			return
		}
		msg2, cs1, cs2, err := hs.WriteMessage(nil, nil)
		if err != nil {
			t.Error(err)
			return
		}
		if !m.write(sc.KindHandshake, msg2) {
			return
		}
		m.sess = sc.NewSession(false, cs1, cs2)
		serve(m)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, hostKey
}

// read is the client's next frame. The client has nothing to say to the relay itself, so a
// text message from it fails the test.
func (m *Machine) read(ctx context.Context) (ch uint32, kind byte, payload []byte, ok bool) {
	for {
		typ, data, err := m.ws.Read(ctx)
		if err != nil {
			return 0, 0, nil, false
		}
		if typ != websocket.MessageBinary {
			m.t.Errorf("the client said %q to the relay", data)
			continue
		}
		if len(data) < 5 {
			m.t.Errorf("a frame of %d bytes", len(data))
			return 0, 0, nil, false
		}
		return binary.BigEndian.Uint32(data), data[4], data[5:], true
	}
}

func (m *Machine) write(kind byte, payload []byte) bool {
	b := binary.BigEndian.AppendUint32(nil, m.ch)
	b = append(b, kind)
	return m.ws.Write(context.Background(), websocket.MessageBinary, append(b, payload...)) == nil
}

// Relay sends the client a message from the relay itself, as text.
func (m *Machine) Relay(method string, params any) bool {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		m.t.Error(err)
		return false
	}
	data, _ := json.Marshal(msg)
	return m.ws.Write(context.Background(), websocket.MessageText, data) == nil
}

// Close ends the channel with a reason, as the relay or the machine would.
func (m *Machine) Close(reason string) bool { return m.write(sc.KindClose, []byte(reason)) }

// Shut closes the client's socket with a code, as a relay process that stops does.
func (m *Machine) Shut(code websocket.StatusCode) { m.ws.Close(code, "") }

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
		if !m.write(sc.KindTransport, r) {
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

// Next is the client's next message, or nil once it has gone or closed the channel.
func (m *Machine) Next() *wire.Message {
	for {
		ch, kind, payload, ok := m.read(context.Background())
		if !ok || kind == sc.KindClose {
			return nil
		}
		if ch != m.ch || kind != sc.KindTransport {
			m.t.Errorf("the client sent kind %d on channel %d", kind, ch)
			return nil
		}
		raw, err := m.sess.Open(payload)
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
