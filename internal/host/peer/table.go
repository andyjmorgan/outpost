package peer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Methods a channel answers itself, before the router.
const (
	// MethodPairClaim spends a pairing token: the only call an unapproved key may make.
	MethodPairClaim = "pair.claim"
	// MethodHostInfo tells a paired client who it is talking to and what it may do.
	MethodHostInfo = "host.info"
)

// CodeForbidden answers a call the client's key has no scope for.
const CodeForbidden = 403

const (
	handshakeTimeout = 10 * time.Second
	unpairedTimeout  = 30 * time.Second
	revokeSweep      = 2 * time.Second
	inboundQueue     = 256
)

// Table owns every client channel on the current relay socket. It implements conn.PeerFrames.
type Table struct {
	HostID string
	Static noise.DHKey
	Store  *Store
	// Router is the agent's methods. Clients reach it; the control plane does not.
	Router *rpc.Router
	// Info is the host description host.info returns.
	Info func() any
	Logf func(format string, args ...any)

	mu     sync.Mutex
	send   func([]byte) error
	cancel context.CancelFunc
	ctx    context.Context
	peers  map[uint32]*Peer
}

type frame struct {
	kind    byte
	payload []byte
}

// Peer is one client's channel: a Noise session carrying one JSON-RPC endpoint.
type Peer struct {
	t        *Table
	id       uint32
	in       chan frame
	kill     chan string
	ctx      context.Context
	cancel   context.CancelFunc
	clientID string
	pub      []byte
	rec      atomic.Pointer[Record] // nil until the key is approved
	sess     *sc.Session
	wmu      sync.Mutex
	ep       *rpc.Endpoint
}

func (t *Table) logf(format string, args ...any) {
	if t.Logf != nil {
		t.Logf(format, args...)
	}
}

// Attach starts serving channels on a new relay socket.
func (t *Table) Attach(send func([]byte) error) {
	t.Detach()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.send = send
	t.peers = map[uint32]*Peer{}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	go t.sweep(t.ctx)
}

// Detach ends every channel: the socket they ran on is gone. Processes are untouched.
func (t *Table) Detach() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
	}
	t.send, t.cancel, t.peers = nil, nil, nil
}

// sweep closes the channels of keys revoked from another process (the CLI).
func (t *Table) sweep(ctx context.Context) {
	tick := time.NewTicker(revokeSweep)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		t.mu.Lock()
		peers := make([]*Peer, 0, len(t.peers))
		for _, p := range t.peers {
			peers = append(peers, p)
		}
		t.mu.Unlock()
		for _, p := range peers {
			if p.rec.Load() != nil && t.Store.Lookup(p.clientID) == nil {
				p.close(sc.ReasonRevoked)
			}
		}
	}
}

// Revoke removes a key and closes its channels now.
func (t *Table) Revoke(clientID string) error {
	_, err := t.Store.Revoke(clientID)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, p := range t.peers {
		if p.clientID == clientID {
			p.close(sc.ReasonRevoked)
		}
	}
	return err
}

// Notify sends a notification to every paired client holding scope (a login link, say).
func (t *Table) Notify(scope, method string, params any) error {
	t.mu.Lock()
	peers := make([]*Peer, 0, len(t.peers))
	for _, p := range t.peers {
		peers = append(peers, p)
	}
	t.mu.Unlock()
	sent := false
	for _, p := range peers {
		if rec := p.rec.Load(); rec != nil && rec.Has(scope) && p.ep != nil {
			if p.ep.Notify(method, params) == nil {
				sent = true
			}
		}
	}
	if !sent {
		return errors.New("no paired client is connected")
	}
	return nil
}

// HandleFrame routes one binary frame from the relay: u32 channel, u8 kind, payload.
func (t *Table) HandleFrame(data []byte) {
	if len(data) < 5 {
		return
	}
	id, kind, payload := binary.BigEndian.Uint32(data), data[4], data[5:]
	t.mu.Lock()
	if t.peers == nil {
		t.mu.Unlock()
		return
	}
	p := t.peers[id]
	if p == nil && kind == sc.KindOpen {
		ctx, cancel := context.WithCancel(t.ctx)
		p = &Peer{t: t, id: id, in: make(chan frame, inboundQueue), kill: make(chan string, 1), ctx: ctx, cancel: cancel}
		t.peers[id] = p
		t.mu.Unlock()
		go p.serve(payload)
		return
	}
	t.mu.Unlock()
	if p == nil {
		return
	}
	if kind == sc.KindClose {
		p.close("gone")
		return
	}
	select {
	case p.in <- frame{kind, payload}:
	default:
		// The queue is bounded. Dropping a record would desynchronise the cipher, so the
		// channel ends instead and the client reconnects.
		p.close(sc.ReasonBackpressure)
	}
}

func (t *Table) write(id uint32, kind byte, payload []byte) error {
	t.mu.Lock()
	send := t.send
	t.mu.Unlock()
	if send == nil {
		return errors.New("no relay socket")
	}
	b := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(b, id)
	b[4] = kind
	return send(append(b, payload...))
}

func (p *Peer) close(reason string) {
	select {
	case p.kill <- reason:
	default:
	}
}

func (p *Peer) recv(d time.Duration) (frame, string) {
	var timeout <-chan time.Time
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case f := <-p.in:
		return f, ""
	case r := <-p.kill:
		return frame{}, r
	case <-timeout:
		return frame{}, "timeout"
	case <-p.ctx.Done():
		return frame{}, "gone"
	}
}

func (p *Peer) serve(open []byte) {
	reason := p.run(open)
	p.cancel()
	if p.ep != nil {
		p.ep.Mux.Close()
	}
	if reason != "gone" {
		_ = p.t.write(p.id, sc.KindClose, []byte(reason))
	}
	p.t.mu.Lock()
	if p.t.peers[p.id] == p {
		delete(p.t.peers, p.id)
	}
	p.t.mu.Unlock()
}

func (p *Peer) run(open []byte) string {
	t := p.t
	var o struct {
		V        int    `json:"v"`
		ClientID string `json:"clientId"`
		Pattern  string `json:"pattern"`
	}
	if json.Unmarshal(open, &o) != nil || o.V != 1 || len(o.ClientID) != 32 {
		return sc.ReasonProtocolError
	}
	p.clientID = o.ClientID
	cfg := sc.HandshakeConfig{Pattern: o.Pattern, Static: t.Static, Prologue: sc.Prologue(o.Pattern, t.HostID, o.ClientID)}
	known := t.Store.Lookup(o.ClientID)
	switch o.Pattern {
	case "IK":
	case "KK":
		if known == nil {
			return sc.ReasonUnknownClient
		}
		pub, err := hex.DecodeString(known.PublicKey)
		if err != nil {
			return sc.ReasonHandshakeFailed
		}
		cfg.PeerStatic = pub
	default:
		return sc.ReasonProtocolError
	}
	hs, err := sc.NewHandshake(cfg)
	if err != nil {
		return sc.ReasonHandshakeFailed
	}
	f, why := p.recv(handshakeTimeout)
	if why != "" {
		return why
	}
	if f.kind != sc.KindHandshake {
		return sc.ReasonProtocolError
	}
	payload, _, _, err := hs.ReadMessage(nil, f.payload)
	if err != nil || len(payload) != 0 { // no application data before the handshake completes
		return sc.ReasonHandshakeFailed
	}
	p.pub = hs.PeerStatic()
	if sc.ClientID(p.pub) != o.ClientID {
		return sc.ReasonHandshakeFailed
	}
	if known != nil {
		want, _ := hex.DecodeString(known.PublicKey)
		if !bytes.Equal(want, p.pub) {
			return sc.ReasonHandshakeFailed
		}
		p.rec.Store(known)
	} else {
		// An authenticated but unapproved key. It may spend a pairing token and nothing
		// else; it is also listed for approval by hand.
		t.Store.AddPending(o.ClientID, p.pub)
	}
	msg2, cs1, cs2, err := hs.WriteMessage(nil, nil)
	if err != nil || cs1 == nil {
		return sc.ReasonHandshakeFailed
	}
	if t.write(p.id, sc.KindHandshake, msg2) != nil {
		return "gone"
	}
	p.sess = sc.NewSession(false, cs1, cs2)
	p.ep = rpc.NewEndpoint(p.ctx, t.Router, p.writeMessage)
	p.ep.Logf = t.logf
	p.ep.Local = p.local
	p.ep.Allow = p.allow
	go p.ep.Run()

	started := time.Now()
	for {
		wait := time.Duration(0)
		if p.rec.Load() == nil {
			if wait = unpairedTimeout - time.Since(started); wait <= 0 {
				return sc.ReasonApprovalRequired
			}
		}
		f, why := p.recv(wait)
		switch {
		case why == "timeout":
			return sc.ReasonApprovalRequired
		case why != "":
			return why
		case f.kind != sc.KindTransport:
			return sc.ReasonProtocolError
		}
		raw, err := p.sess.Open(f.payload)
		if err != nil {
			return sc.ReasonDecryptFailed
		}
		if raw == nil {
			continue
		}
		var msg wire.Message
		if json.Unmarshal(raw, &msg) != nil || msg.JSONRPC != wire.Version {
			return sc.ReasonProtocolError
		}
		if p.rec.Load() == nil && msg.Method != MethodPairClaim {
			return sc.ReasonApprovalRequired
		}
		p.ep.Dispatch(&msg)
	}
}

// writeMessage encrypts one JSON-RPC message and sends its records in order.
func (p *Peer) writeMessage(msg *wire.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	recs, err := p.sess.Seal(data)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if err := p.t.write(p.id, sc.KindTransport, r); err != nil {
			p.close("gone")
			return err
		}
	}
	return nil
}

func (p *Peer) local(msg *wire.Message) bool {
	switch msg.Method {
	case MethodPairClaim:
		if p.rec.Load() != nil {
			p.ep.Answer(msg, nil, wire.Errorf(wire.CodeConflict, "this client is already paired"))
			return true
		}
		var params struct {
			Token string `json:"token"`
			Name  string `json:"name"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		if len(params.Name) > 80 {
			params.Name = params.Name[:80]
		}
		rec, err := p.t.Store.Claim(params.Token, p.clientID, p.pub, params.Name)
		if err != nil {
			p.t.logf("pairing refused for client %s", p.clientID)
			p.ep.Answer(msg, nil, wire.Errorf(CodeForbidden, "pairing token is not valid"))
			p.close(sc.ReasonPairingFailed)
			return true
		}
		p.rec.Store(rec)
		p.t.logf("paired client %s (%s) with scopes %v", p.clientID, rec.Name, rec.Scopes)
		p.ep.Answer(msg, map[string]any{"clientId": rec.ClientID, "scopes": rec.Scopes}, nil)
		return true
	case MethodHostInfo:
		rec := p.rec.Load()
		if rec == nil {
			return false
		}
		var info any
		if p.t.Info != nil {
			info = p.t.Info()
		}
		p.ep.Answer(msg, map[string]any{"hostId": p.t.HostID, "clientId": rec.ClientID, "scopes": rec.Scopes, "host": info}, nil)
		return true
	}
	return false
}

func (p *Peer) allow(method string) error {
	rec := p.rec.Load()
	if rec == nil {
		return wire.Errorf(CodeForbidden, "this client is not paired")
	}
	if scope := ScopeFor(method); !rec.Has(scope) {
		return wire.Errorf(CodeForbidden, "this client's key lacks the %q scope that %s needs", scope, method)
	}
	return nil
}
