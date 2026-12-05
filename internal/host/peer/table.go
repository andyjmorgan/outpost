package peer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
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
	// Owner is the account this machine was enrolled to (the identity provider's subject).
	Owner string
	// MCPURL is the configured Outpost MCP endpoint, where mcp.set fetches the owner's MCP key.
	MCPURL string
	// Verifier checks identity tokens. Without one, or without an Owner, no new key is trusted.
	Verifier Verifier
	// Info is the host description host.info returns.
	Info func() wire.HostHelloParams
	Logf func(format string, args ...any)
	// Directory is the account's other machines and their levels (nil: no machine-to-machine
	// channels either way).
	Directory *Directory

	// mcp.set: the order changes were asked in, and the last one applied.
	mcpSeq     atomic.Uint64
	mcpMu      sync.Mutex
	mcpApplied uint64

	mu     sync.Mutex
	send   func([]byte) error
	cancel context.CancelFunc
	ctx    context.Context
	peers  map[uint32]*Peer
	// dials are the channels this machine opened to its siblings, under ids with sc.DialBit.
	dials    map[uint32]*dialed
	nextDial uint32
	// locals are the channels of clients on this computer (ServeLocal). They are not the relay
	// socket's, so they outlive it.
	locals map[*Peer]struct{}
	// OnPresence, when set, is called when AppInUse may have changed. It must not block.
	OnPresence func()
	// sweeping keeps the two sweeps from running at once.
	sweeping sync.Mutex
}

// Identity is what a verified identity token says.
type Identity struct {
	Subject string
	// Nonce is the value the client put in its sign-in request: the fingerprint of its key.
	Nonce string
	Name  string
}

// Verifier checks that a token was signed by the identity provider, for the web client, and
// has not expired.
type Verifier interface {
	Verify(ctx context.Context, idToken string) (Identity, error)
}

// DevVerifier is the stand-in for a development server with no identity provider: the token
// is the key's own nonce, and the account is "dev". It proves nothing and is never used when a
// machine is enrolled.
type DevVerifier struct{}

func (DevVerifier) Verify(_ context.Context, token string) (Identity, error) {
	return Identity{Subject: "dev", Nonce: token, Name: "Development browser"}, nil
}

// KeyNonce is the nonce a client must sign in with for its key to be trusted: a fingerprint
// of the key, so a token is only good for the key it was issued for.
func KeyNonce(pub []byte) string {
	sum := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(sum[:])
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
	// sibling is the machine on the other end of a machine-to-machine channel ("" for a
	// browser's or a grant's). Set under Table.mu.
	sibling string
	sess    *sc.Session
	wmu     sync.Mutex
	// away is set while the client says its person is not using it (client.presence).
	away atomic.Bool
	ep   *rpc.Endpoint
	// out sends a frame on a local channel's own connection. Nil for a channel on the relay
	// socket, which is written to under its id.
	out func(kind byte, payload []byte) error
}

// write sends one frame to the channel's client.
func (p *Peer) write(kind byte, payload []byte) error {
	if p.out != nil {
		return p.out(kind, payload)
	}
	return p.t.write(p.id, kind, payload)
}

// everyone is every client channel open now: the relay socket's and this computer's.
func (t *Table) everyone() []*Peer {
	t.mu.Lock()
	defer t.mu.Unlock()
	peers := make([]*Peer, 0, len(t.peers)+len(t.locals))
	for _, p := range t.peers {
		peers = append(peers, p)
	}
	for p := range t.locals {
		peers = append(peers, p)
	}
	return peers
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
	t.send, t.cancel, t.peers, t.dials = nil, nil, nil, nil
}

// sweep keeps connected browsers' idle timers fresh, drops keys that are no longer active, and
// closes the channels of keys revoked or dropped, including from another process (the CLI).
//
// One runs for the relay socket and one for this computer's clients (ServeLocal), since either
// can be there without the other. Each looks at every channel, one at a time: a key that expires
// is found expired once, and whichever finds it must close all its channels for that reason.
func (t *Table) sweep(ctx context.Context) {
	tick := time.NewTicker(revokeSweep)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		t.sweepOnce()
	}
}

func (t *Table) sweepOnce() {
	t.sweeping.Lock()
	defer t.sweeping.Unlock()
	peers := t.everyone()
	// A browser that stays connected is in use: its idle timer must not run out under it.
	for _, p := range peers {
		if rec := p.rec.Load(); rec != nil && rec.Grant == nil && time.Since(rec.LastUsed) > time.Hour {
			if fresh := t.Store.Use(p.clientID, time.Now()); fresh != nil {
				p.rec.Store(fresh)
			}
		}
	}
	expired := t.Store.Expire(time.Now())
	for _, p := range peers {
		switch {
		case p.rec.Load() == nil:
		case slices.Contains(expired, p.clientID):
			p.close(sc.ReasonGrantExpired)
		case t.Store.Lookup(p.clientID) == nil:
			p.close(sc.ReasonRevoked)
		}
	}
}

// Revoke removes a key and closes its channels now.
func (t *Table) Revoke(clientID string) error {
	_, err := t.Store.Revoke(clientID)
	t.closeClient(clientID, sc.ReasonRevoked)
	return err
}

// closeClient ends every open channel of one key.
func (t *Table) closeClient(clientID, reason string) {
	for _, p := range t.everyone() {
		if p.clientID == clientID {
			p.close(reason)
		}
	}
}

// Notify sends a notification to every trusted browser holding scope (a login link, say).
func (t *Table) Notify(scope, method string, params any) error {
	peers := t.everyone()
	sent := false
	for _, p := range peers {
		// Only the owner's own browsers: a notification can carry a login link, which a service
		// holding a grant has no business seeing.
		if rec := p.rec.Load(); rec != nil && rec.Grant == nil && rec.Has(scope) && p.ep != nil {
			if p.ep.Notify(method, params) == nil {
				sent = true
			}
		}
	}
	if !sent {
		return errors.New("no client is connected")
	}
	return nil
}

// HandleFrame routes one binary frame from the relay: u32 channel, u8 kind, payload.
func (t *Table) HandleFrame(data []byte) {
	if len(data) < 5 {
		return
	}
	id, kind, payload := binary.BigEndian.Uint32(data), data[4], data[5:]
	if id&sc.DialBit != 0 {
		t.handleDialed(id, kind, payload)
		return
	}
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
		_ = p.write(sc.KindClose, []byte(reason))
	}
	p.t.mu.Lock()
	if p.out != nil {
		delete(p.t.locals, p)
	} else if p.t.peers[p.id] == p {
		delete(p.t.peers, p.id)
	}
	p.t.mu.Unlock()
	if p.rec.Load() != nil {
		p.t.presenceChanged()
	}
}

// AppInUse reports whether a person is using an app on this machine's sessions right now: one
// of the owner's own clients has a channel open, through the relay or on this computer, and has
// not said its person is away (client.presence). A client that says nothing counts while its
// channel is open: the iOS app loses its channels when it leaves the screen, and a client from
// before the message cannot say. A service holding a grant and another machine are not apps.
func (t *Table) AppInUse() bool {
	for _, p := range t.everyone() {
		if rec := p.rec.Load(); rec != nil && rec.Grant == nil && p.sibling == "" && !p.away.Load() {
			return true
		}
	}
	return false
}

func (t *Table) presenceChanged() {
	if t.OnPresence != nil {
		t.OnPresence()
	}
}

func (p *Peer) run(open []byte) string {
	t := p.t
	var o struct {
		V        int    `json:"v"`
		ClientID string `json:"clientId"`
		Pattern  string `json:"pattern"`
		// Sibling is set by the relay on a channel another of the owner's machines opened.
		Sibling string `json:"sibling"`
	}
	if json.Unmarshal(open, &o) != nil || o.V != 1 {
		return sc.ReasonProtocolError
	}
	if o.Sibling != "" {
		// Only the relay says a channel is another machine's. A client on this computer cannot.
		if p.out != nil || o.Pattern != "IK" || o.ClientID != "" {
			return sc.ReasonProtocolError
		}
		return p.runSibling(o.Sibling)
	}
	if len(o.ClientID) != 32 {
		return sc.ReasonProtocolError
	}
	p.clientID = o.ClientID
	cfg := sc.HandshakeConfig{Pattern: o.Pattern, Static: t.Static, Prologue: sc.Prologue(o.Pattern, t.HostID, o.ClientID)}
	known := t.Store.Lookup(o.ClientID)
	if known != nil && !known.Active(time.Now()) {
		t.Store.Expire(time.Now())
		if known.Grant != nil {
			return sc.ReasonGrantExpired
		}
		// A browser away too long is a stranger again: it is trusted anew when it signs in.
		known = nil
	}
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
	// A machine's key never opens a browser's channel: siblings come through the relay's
	// machine-to-machine channels, under their level, or not at all.
	if t.Directory != nil && t.Directory.Sibling(p.pub) != nil {
		return sc.ReasonUnknownClient
	}
	if known != nil {
		want, _ := hex.DecodeString(known.PublicKey)
		if !bytes.Equal(want, p.pub) {
			return sc.ReasonHandshakeFailed
		}
		p.rec.Store(known)
	}
	// Otherwise this is an authenticated key the machine has not seen. It may present its
	// owner's identity token.
	msg2, cs1, cs2, err := hs.WriteMessage(nil, nil)
	if err != nil || cs1 == nil {
		return sc.ReasonHandshakeFailed
	}
	if p.write(sc.KindHandshake, msg2) != nil {
		return "gone"
	}
	p.sess = sc.NewSession(false, cs1, cs2)
	if known != nil {
		t.presenceChanged()
	}
	p.ep = rpc.NewEndpoint(p.ctx, t.Router, p.writeMessage)
	p.ep.Logf = t.logf
	p.ep.Local = p.local
	p.ep.Allow = p.allow
	p.ep.Who = p.who
	go p.ep.Run()

	started := time.Now()
	used := false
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
		if !used {
			// A key's idle timer restarts on the first record sealed with this channel's keys: a
			// replayed first handshake message cannot produce one, so a relay cannot keep a key
			// alive on its own.
			used = true
			if rec := p.rec.Load(); rec != nil {
				fresh := t.Store.Use(p.clientID, time.Now())
				if fresh == nil {
					return sc.ReasonGrantExpired
				}
				p.rec.Store(fresh)
			}
		}
		if raw == nil {
			continue
		}
		var msg wire.Message
		if json.Unmarshal(raw, &msg) != nil || msg.JSONRPC != wire.Version {
			return sc.ReasonProtocolError
		}
		if p.rec.Load() == nil && msg.Method != wire.MethodAuthToken {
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
		if err := p.write(sc.KindTransport, r); err != nil {
			p.close("gone")
			return err
		}
	}
	return nil
}

func (p *Peer) local(msg *wire.Message) bool {
	if p.expired() {
		p.ep.Answer(msg, nil, errGrantExpired)
		return true
	}
	switch msg.Method {
	case wire.MethodGrantsList, wire.MethodMcpSet:
		p.grants(msg)
		return true
	case wire.MethodClientPresence:
		var params wire.ClientPresenceParams
		if json.Unmarshal(msg.Params, &params) == nil && p.away.Swap(!params.Active) == params.Active {
			p.t.presenceChanged()
		}
		return true
	case wire.MethodAuthToken:
		if p.rec.Load() != nil {
			p.ep.Answer(msg, wire.AuthTokenResult{ClientID: p.clientID, Scopes: p.rec.Load().Scopes}, nil)
			return true
		}
		var params wire.AuthTokenParams
		_ = json.Unmarshal(msg.Params, &params)
		rec, err := p.trust(wire.Val(params.IDToken, ""))
		if err != nil {
			p.t.logf("client %s was not trusted: %v", p.clientID, err)
			p.ep.Answer(msg, nil, wire.Errorf(CodeForbidden, "%s", err.Error()))
			p.close(sc.ReasonNotTrusted)
			return true
		}
		p.rec.Store(rec)
		p.t.presenceChanged()
		p.t.logf("trusted client %s (%s)", p.clientID, rec.Name)
		p.ep.Answer(msg, wire.AuthTokenResult{ClientID: rec.ClientID, Scopes: rec.Scopes}, nil)
		return true
	case wire.MethodHostInfo:
		rec := p.rec.Load()
		if rec == nil {
			return false
		}
		res := wire.HostInfoResult{HostID: p.t.HostID, ClientID: rec.ClientID, Scopes: rec.Scopes}
		// The host description names the machine, its user and home directory, and the tools
		// installed on it: that is reading the machine, so it needs view. A key without view
		// learns only who it is talking to and what it may do.
		if rec.Has(ScopeView) && p.t.Info != nil {
			res.Host = wire.Ptr(p.t.Info())
		}
		p.ep.Answer(msg, res, nil)
		return true
	}
	return false
}

// trust decides whether this channel's key belongs to the machine's owner. The key itself was
// proven by the handshake; the token proves who holds it. Three things must line up: the
// identity provider signed the token, it names the account this machine is enrolled to, and
// it was issued for exactly this key.
func (p *Peer) trust(idToken string) (*Record, error) {
	t := p.t
	if t.Verifier == nil || t.Owner == "" {
		return nil, errors.New("this machine is not enrolled to an account")
	}
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	id, err := t.Verifier.Verify(ctx, idToken)
	if err != nil {
		// The client is told only that much; the reason stays in this machine's log.
		t.logf("client %s: checking its sign-in token: %v", p.clientID, err)
		return nil, errors.New("the sign-in token is not valid")
	}
	if id.Subject != t.Owner {
		return nil, errors.New("this machine belongs to another account")
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(KeyNonce(p.pub))) != 1 {
		return nil, errors.New("the sign-in token was not issued for this browser")
	}
	name := id.Name
	if len(name) > 80 {
		name = name[:80]
	}
	return t.Store.Add(p.clientID, p.pub, name, AllScopes)
}

var errGrantExpired = wire.Errorf(CodeForbidden, "this delegated key is no longer trusted")

// expired reports whether the channel's key is a grant this machine no longer honours (one from
// before the single MCP key), and then closes the channel.
func (p *Peer) expired() bool {
	rec := p.rec.Load()
	// A browser's idle limit counts time without a channel, so an open one never runs out.
	if rec == nil || rec.Grant == nil || rec.Active(time.Now()) {
		return false
	}
	p.close(sc.ReasonGrantExpired)
	return true
}

// who names this channel's key to a handler, which needs it when what a call may do depends on
// its arguments (a session started in full-access mode needs the terminal scope).
func (p *Peer) who() rpc.Caller {
	rec := p.rec.Load()
	if rec == nil {
		return rpc.Caller{}
	}
	return rpc.Caller{ClientID: rec.ClientID, Scopes: slices.Clone(rec.Scopes), Delegated: rec.Grant != nil}
}

func (p *Peer) allow(method string) error {
	rec := p.rec.Load()
	if rec == nil {
		return wire.Errorf(CodeForbidden, "this client is not trusted yet")
	}
	if p.expired() {
		return errGrantExpired
	}
	if scope := ScopeFor(method); !rec.Has(scope) {
		return wire.Errorf(CodeForbidden, "this client's key lacks the %q scope that %s needs", scope, method)
	}
	if rec.Grant != nil && !GrantMethods[method] {
		return wire.Errorf(CodeForbidden, "a delegated key may only reach sessions, not %s", method)
	}
	return nil
}
