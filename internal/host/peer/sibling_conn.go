package peer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// ErrSiblingOff: machine-to-machine access is off (the server's siblingAccess switch), or this
// machine has not been sent its directory on this connection yet.
var ErrSiblingOff = errors.New("reaching your other machines from this one is off")

// ErrSiblingOffline: the other machine is not connected.
var ErrSiblingOffline = errors.New("offline")

// runSibling serves a channel another of the owner's machines (source, as the relay names it)
// opened to this one: the Noise IK handshake under the sibling prologue, then every call
// checked against the source's level as this machine's directory has it (CHECK 2).
func (p *Peer) runSibling(source string) string {
	t := p.t
	d := t.Directory
	if d == nil {
		return sc.ReasonUnknownSibling
	}
	if _, on := d.Switches(); !on || !d.Ready() {
		return sc.ReasonSiblingOff
	}
	sib := d.SiblingByID(source)
	if sib == nil {
		t.access.add(source, "", "relay.dial", "refused:unknown_sibling")
		return sc.ReasonUnknownSibling
	}
	want, err := hex.DecodeString(sib.NoisePub)
	if err != nil {
		return sc.ReasonUnknownSibling
	}
	// Named before the handshake, under the table lock, so a directory change that lands
	// while it runs closes this channel too (SiblingsChanged).
	t.mu.Lock()
	p.sibling, p.clientID = source, rpc.CallerSibling+":"+source
	t.mu.Unlock()
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: "IK", Static: t.Static, Prologue: sc.SiblingPrologue(source, t.HostID)})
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
	if err != nil || len(payload) != 0 {
		return sc.ReasonHandshakeFailed
	}
	// The key the caller proved must be the one the directory lists for the machine the relay
	// says is calling. A browser's key, or a machine's key under another id, is refused.
	if string(hs.PeerStatic()) != string(want) {
		t.access.add(source, sib.Level, "relay.dial", "refused:unknown_key")
		return sc.ReasonUnknownSibling
	}
	// And still the key, and the switch still on, now that the handshake is done.
	if _, on := d.Switches(); !on {
		return sc.ReasonSiblingOff
	}
	if now := d.SiblingByID(source); now == nil || now.NoisePub != sib.NoisePub {
		return sc.ReasonLevelChanged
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
	p.ep.Local = p.siblingLocal
	p.ep.Allow = func(method string) error {
		// The command kind was checked before dispatch (siblingCheck); this keeps the method
		// list the endpoint's own last word.
		if SiblingMethodLevel(method) == "" || (method != wire.MethodCommand && !SiblingAllows(p.currentLevel(), method, "")) {
			return wire.Errorf(CodeForbidden, "another machine may not call %s here", method)
		}
		return nil
	}
	p.ep.Who = func() rpc.Caller { return SiblingCaller(source, p.currentLevel()) }
	go p.ep.Run()
	t.logf("machine %s opened a channel (%s)", source, sib.Level)
	for {
		f, why := p.recv(0)
		switch {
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
		// Every call, request or notification, is checked here and counted; only the stream
		// flow control of calls already allowed passes as is.
		if msg.Method != "" && !streamMethod(msg.Method) {
			if err := p.siblingCheck(&msg); err != nil {
				if msg.IsRequest() {
					p.ep.Answer(&msg, nil, err)
				}
				continue
			}
		}
		p.ep.Dispatch(&msg)
	}
}

// streamMethod: the channel's own flow control, carried for the calls already allowed.
func streamMethod(m string) bool {
	switch m {
	case wire.MethodStreamData, wire.MethodStreamEof, wire.MethodStreamError, wire.MethodStreamAck:
		return true
	}
	return false
}

// currentLevel is the source's level now (a lowered level also closes the channel, but a call
// already decrypted is judged by the current one).
func (p *Peer) currentLevel() string {
	if s := p.t.Directory.SiblingByID(p.sibling); s != nil {
		return s.Level
	}
	return ""
}

// siblingCheck is CHECK 2 for one call: the method, and a session command's kind, against the
// source's level. Each decision is counted for the Activity tab.
func (p *Peer) siblingCheck(msg *wire.Message) error {
	level := p.currentLevel()
	method, op := msg.Method, ""
	if method == wire.MethodCommand {
		var c struct {
			Op string `json:"op"`
		}
		_ = json.Unmarshal(msg.Params, &c)
		op = c.Op
	}
	what := method
	if op != "" {
		what = "command:" + op
	}
	if level == "" || !SiblingAllows(level, method, op) {
		p.t.access.add(p.sibling, level, what, "refused:level")
		need := SiblingMethodLevel(method)
		if method == wire.MethodCommand {
			need = SiblingCommandLevel(op)
		}
		if need == "" {
			return wire.Errorf(CodeForbidden, "another machine may not use %s here", what)
		}
		return wire.Errorf(CodeForbidden, "%s needs %s access for your machine here (it has %s): set it in Outpost under Preferences → Device security.", what, need, level)
	}
	p.t.access.add(p.sibling, level, what, "allowed")
	return nil
}

// siblingLocal answers what a sibling's channel answers itself: host.info, as a browser's
// channel does, under the level's caller.
func (p *Peer) siblingLocal(msg *wire.Message) bool {
	if msg.Method != wire.MethodHostInfo {
		return false
	}
	c := SiblingCaller(p.sibling, p.currentLevel())
	res := wire.HostInfoResult{HostID: p.t.HostID, ClientID: c.ClientID, Scopes: c.Scopes}
	if p.t.Info != nil && c.Has(ScopeView) {
		res.Host = wire.Ptr(p.t.Info())
	}
	p.ep.Answer(msg, res, nil)
	return true
}

// SiblingsChanged closes the channels of machines whose level or key changed or that were
// removed (Directory.Changed): their next channel is judged afresh. Sessions already started
// keep running.
func (t *Table) SiblingsChanged(deviceIDs []string) {
	gone := set(deviceIDs...)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, p := range t.peers {
		if p.sibling != "" && gone[p.sibling] {
			p.close(sc.ReasonLevelChanged)
		}
	}
	for _, o := range t.dials {
		if gone[o.target] {
			o.fail(errors.New("the machine's access changed"))
		}
	}
}

// Dialling: this machine's channels to its siblings.

// dialed is one channel this machine opened to a sibling.
type dialed struct {
	t      *Table
	id     uint32
	target string
	in     chan frame
	ctx    context.Context
	cancel context.CancelFunc
	sess   *sc.Session
	wmu    sync.Mutex
	ep     *rpc.Endpoint
	once   sync.Once
	mu     sync.Mutex
	err    error
}

func (o *dialed) fail(err error) {
	o.mu.Lock()
	if o.err == nil {
		o.err = err
	}
	o.mu.Unlock()
	o.cancel()
}

// DialSibling opens an encrypted channel to another of the owner's machines through the relay:
// Noise IK to the key this machine's directory lists for it, under a prologue binding both
// device ids. Calls on it run there as this machine, at the level its owner set.
func (t *Table) DialSibling(ctx context.Context, target string) (*SiblingConn, error) {
	d := t.Directory
	if d == nil {
		return nil, ErrSiblingOff
	}
	if _, on := d.Switches(); !on || !d.Ready() {
		return nil, ErrSiblingOff
	}
	sib := d.SiblingByID(target)
	if sib == nil {
		return nil, fmt.Errorf("%s is not one of your machines with Outpost connected", target)
	}
	pub, err := hex.DecodeString(sib.NoisePub)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.peers == nil {
		t.mu.Unlock()
		return nil, errors.New("this machine is not connected to Outpost")
	}
	if t.dials == nil {
		t.dials = map[uint32]*dialed{}
	}
	t.nextDial = (t.nextDial + 1) &^ sc.DialBit
	if t.nextDial == 0 {
		t.nextDial = 1
	}
	o := &dialed{t: t, id: t.nextDial | sc.DialBit, target: target, in: make(chan frame, inboundQueue)}
	o.ctx, o.cancel = context.WithCancel(t.ctx)
	t.dials[o.id] = o
	t.mu.Unlock()
	ok := false
	defer func() {
		if !ok {
			o.close()
		}
	}()
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: "IK", Initiator: true, Static: t.Static, PeerStatic: pub, Prologue: sc.SiblingPrologue(t.HostID, target)})
	if err != nil {
		return nil, err
	}
	req, _ := json.Marshal(map[string]string{"target": target})
	if err := t.write(o.id, sc.KindDial, req); err != nil {
		return nil, err
	}
	msg1, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return nil, err
	}
	if err := t.write(o.id, sc.KindHandshake, msg1); err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	var f frame
	select {
	case f = <-o.in:
	case <-hctx.Done():
		return nil, fmt.Errorf("%s did not answer", sib.Name)
	case <-o.ctx.Done():
		return nil, o.reason()
	}
	if f.kind == sc.KindClose {
		return nil, closeError(sib.Name, string(f.payload))
	}
	if f.kind != sc.KindHandshake {
		return nil, errors.New("the other machine answered out of turn")
	}
	if _, cs1, cs2, err := hs.ReadMessage(nil, f.payload); err != nil || cs1 == nil {
		return nil, errors.New("the other machine's key does not match")
	} else {
		o.sess = sc.NewSession(true, cs1, cs2)
	}
	o.ep = rpc.NewEndpoint(o.ctx, nil, o.writeMessage)
	o.ep.Logf = t.logf
	go o.ep.Run()
	go o.read()
	ok = true
	return &SiblingConn{o: o}, nil
}

func (o *dialed) reason() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return o.err
	}
	return errors.New("the channel closed")
}

// closeError says why the relay or the other machine ended a channel.
func closeError(name, reason string) error {
	switch reason {
	case sc.ReasonSiblingOff:
		return ErrSiblingOff
	case sc.ReasonTargetOffline, sc.ReasonHostGone:
		return fmt.Errorf("%s is %w", name, ErrSiblingOffline)
	case sc.ReasonUnknownSibling, sc.ReasonNotAllowed:
		return fmt.Errorf("%s does not know this machine yet: both must be online with Outpost up to date", name)
	}
	return fmt.Errorf("%s closed the channel (%s)", name, reason)
}

func (o *dialed) read() {
	for {
		select {
		case <-o.ctx.Done():
			return
		case f := <-o.in:
			if f.kind == sc.KindClose {
				o.fail(closeError(o.target, string(f.payload)))
				o.close()
				return
			}
			raw, err := o.sess.Open(f.payload)
			if err != nil {
				o.fail(err)
				o.close()
				return
			}
			if raw == nil {
				continue
			}
			var msg wire.Message
			if json.Unmarshal(raw, &msg) == nil {
				o.ep.Dispatch(&msg)
			}
		}
	}
}

func (o *dialed) writeMessage(msg *wire.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	o.wmu.Lock()
	defer o.wmu.Unlock()
	recs, err := o.sess.Seal(data)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if err := o.t.write(o.id, sc.KindTransport, r); err != nil {
			return err
		}
	}
	return nil
}

func (o *dialed) close() {
	o.once.Do(func() {
		o.cancel()
		if o.ep != nil {
			o.ep.Mux.Close()
		}
		_ = o.t.write(o.id, sc.KindClose, []byte("client_gone"))
		o.t.mu.Lock()
		if o.t.dials[o.id] == o {
			delete(o.t.dials, o.id)
		}
		o.t.mu.Unlock()
	})
}

// handleDialed routes a frame on a channel this machine dialled.
func (t *Table) handleDialed(id uint32, kind byte, payload []byte) {
	t.mu.Lock()
	o := t.dials[id]
	t.mu.Unlock()
	if o == nil {
		return
	}
	select {
	case o.in <- frame{kind, payload}:
	default:
		o.fail(errors.New("the other machine sent more than this one could take"))
		o.close()
	}
}

// SiblingConn is an open channel to a sibling: calls on it run there.
type SiblingConn struct{ o *dialed }

// Call calls method on the sibling and decodes its result into out.
func (c *SiblingConn) Call(ctx context.Context, method string, params, out any) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.o.ctx.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	resp, err := c.o.ep.Call(ctx, method, params)
	if err != nil {
		if c.o.ctx.Err() != nil {
			return c.o.reason()
		}
		return err
	}
	if out != nil && resp != nil && resp.Result != nil {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

// Close ends the channel.
func (c *SiblingConn) Close() { c.o.close() }

// Access events: what siblings did here, counted per minute and sent to the control plane.

type accessKey struct {
	at                             time.Time
	source, class, method, outcome string
}

type accessLog struct {
	mu     sync.Mutex
	counts map[accessKey]int64
}

func (a *accessLog) add(source, class, method, outcome string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.counts == nil {
		a.counts = map[accessKey]int64{}
	}
	if len(a.counts) >= 1000 {
		return // the control plane takes far fewer a minute anyway
	}
	// The method is the caller's to choose: a long one is cut, so a report stays far below the
	// relay's frame limit.
	a.counts[accessKey{time.Now().UTC().Truncate(time.Minute), label(source), class, label(method), label(outcome)}]++
}

// label bounds one audit field (real method names are far shorter): even escaped six times
// over in JSON, a full report stays under the relay's 1 MiB frame limit.
func label(s string) string {
	cut := len(s) > 64
	if cut {
		s = s[:60]
	}
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if cut {
		s += "…"
	}
	return s
}

func (a *accessLog) take() []wire.AccessEvent {
	a.mu.Lock()
	counts := a.counts
	a.counts = nil
	a.mu.Unlock()
	out := make([]wire.AccessEvent, 0, len(counts))
	for k, n := range counts {
		out = append(out, wire.AccessEvent{At: k.at.Format(time.RFC3339), Source: k.source, Class: wire.MachineLevel(k.class), Method: k.method, Outcome: k.outcome, Count: n})
	}
	return out
}

// reportAccess sends what siblings did about once a minute, while the socket lasts.
func (t *Table) reportAccess(ctx context.Context) {
	every := t.AccessEvery
	if every <= 0 {
		every = time.Minute
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if t.Report == nil {
			continue
		}
		if events := t.access.take(); len(events) > 0 {
			if err := t.Report(wire.MethodHostAccess, wire.HostAccessParams{Events: events}); err != nil {
				t.logf("reporting machine access: %v", err)
			}
		}
	}
}
