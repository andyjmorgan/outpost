package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// linkQueue is how many frames may wait for one end of a machine-to-machine channel before it
// is closed: a slow machine fills its own queue, never the other machine's read loop.
const linkQueue = 256

// link is one machine's end of a machine-to-machine channel. Frames the machine sends on
// channel ch wait in its queue and go to the far end; frames from the far end are written to
// the machine on ch. The far end is the other machine's link when both sockets are at this
// process, and a stream on the mesh when the other machine's socket is at another.
type link struct {
	host *hostConn // the machine this end is on
	ch   uint32
	out  chan []byte // kind + payload, from this machine, for the far end
	done chan struct{}
	// held counts what waits in out, and the frame being sent, against the machine's account
	// (held.go).
	held *heldQueue

	mu    sync.Mutex
	ended bool
	// send writes one frame to the far end; hangup tells the far end this end has closed, and
	// why. Both are set once the far end is found (wire).
	send   func(kind byte, payload []byte) error
	hangup func(reason []byte)
}

// wire joins the link to its far end. It reports false when the link ended while the far end
// was being found; the far end is then told at once.
func (l *link) wire(send func(byte, []byte) error, hangup func([]byte)) bool {
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		hangup([]byte(sc.ReasonHostGone))
		return false
	}
	l.send, l.hangup = send, hangup
	l.mu.Unlock()
	return true
}

func (l *link) writer() {
	for {
		select {
		case b := <-l.out:
			err := l.send(b[0], b[1:])
			l.held.sub(len(b))
			if err != nil {
				l.shut([]byte(sc.ReasonHostGone))
				return
			}
		case <-l.done:
			return
		}
	}
}

func (l *link) enqueue(kind byte, payload []byte) bool {
	b := append([]byte{kind}, payload...)
	if !l.held.add(len(b)) {
		// The link has ended, or was just closed for what the account or the process holds.
		return true
	}
	select {
	case l.out <- b:
		return true
	case <-l.done:
		l.held.sub(len(b))
		return true
	default:
		l.held.sub(len(b))
		return false
	}
}

// newLink is an end of a machine-to-machine channel on h, not yet given a channel number.
func (s *Server) newLink(h *hostConn) *link {
	l := &link{host: h, out: make(chan []byte, linkQueue), done: make(chan struct{})}
	l.held = s.heldOpen(h.owner, heldLink, l.shed)
	return l
}

// shed closes the channel at both ends as one that fell behind and drops what is queued. It
// is how a limit on what is held closes a link (held.go).
func (l *link) shed() {
	l.shut([]byte(sc.ReasonBackpressure))
	for {
		select {
		case <-l.out:
		default:
			return
		}
	}
}

// end closes this end once, telling its machine why when tell is set. It returns how to tell
// the far end, when this call was the one that closed it and the far end is known.
func (l *link) end(tell bool, reason []byte) (hangup func([]byte), closed bool) {
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		return nil, false
	}
	l.ended = true
	hangup = l.hangup
	l.mu.Unlock()
	close(l.done)
	// Nothing queued is sent after this.
	l.held.end()
	l.host.mu.Lock()
	if l.host.links[l.ch] == l {
		delete(l.host.links, l.ch)
	}
	l.host.mu.Unlock()
	if tell {
		go func() { _ = l.host.frame(l.ch, sc.KindClose, reason) }()
	}
	return hangup, true
}

// shut ends the channel at both ends: each machine is told why, once.
func (l *link) shut(reason []byte) {
	if hangup, ok := l.end(true, reason); ok && hangup != nil {
		hangup(reason)
	}
}

// hungUp is the machine closing its own end: only the far end is told.
func (l *link) hungUp(reason []byte) {
	if hangup, ok := l.end(false, nil); ok && hangup != nil {
		hangup(reason)
	}
}

// farGone is the far end closing: only this end's machine is told.
func (l *link) farGone(reason []byte) { l.end(true, reason) }

// dialled is how many of the machine's links it dialled itself; h.mu is held.
func (h *hostConn) dialled() int {
	n := 0
	for ch := range h.links {
		if ch&sc.DialBit != 0 {
			n++
		}
	}
	return n
}

// addLink gives the machine a link. With ch 0 the relay numbers the channel; otherwise ch is
// the one the machine picked for a dial (dial holds those to hostDials). It reports false when
// the machine's socket has gone, the channel is taken, or hostClients links have been dialled
// to the machine already.
func (h *hostConn) addLink(l *link, ch uint32) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients == nil {
		return false
	}
	if h.links == nil {
		h.links = map[uint32]*link{}
	}
	if ch == 0 {
		if len(h.links)-h.dialled() >= hostClients {
			return false
		}
		h.nextID++
		ch = h.nextID
	} else if h.links[ch] != nil {
		return false
	}
	l.ch = ch
	h.links[ch] = l
	return true
}

// relayLink forwards a frame from a machine on one of its machine-to-machine channels; it
// reports whether ch was one.
func (h *hostConn) relayLink(ch uint32, kind byte, payload []byte) bool {
	h.mu.Lock()
	l := h.links[ch]
	h.mu.Unlock()
	if l == nil {
		return false
	}
	switch {
	case kind == sc.KindClose:
		// The machine hung up: tell the other end, not this one.
		l.hungUp(payload)
	case !l.enqueue(kind, payload):
		l.shut([]byte(sc.ReasonBackpressure))
	}
	return true
}

func validDialTarget(id string) bool {
	return id != "" && len(id) <= 128 && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

// dial opens a machine-to-machine channel for h on its channel ch, to the machine its frame
// names: CHECK 1. Both machines' connections must have proved their keys and been sent their
// directory, belong to one account, and the server's siblingAccess switch must be on. The
// relay forwards the channel's frames and reads none of them; the target checks every call
// (CHECK 2).
//
// The dialling machine does not wait for an answer before it sends its first frame, so the
// channel is registered here, on the read loop, and its frames queue while the target is
// found: at this process, or at another through the mesh.
func (s *Server) dial(h *hostConn, ch uint32, payload []byte) {
	var p struct {
		Target string `json:"target"`
	}
	refuse := func(reason string) {
		_ = h.frame(ch, sc.KindClose, []byte(reason))
	}
	if ch&sc.DialBit == 0 || json.Unmarshal(payload, &p) != nil || !validDialTarget(p.Target) {
		refuse(sc.ReasonProtocolError)
		return
	}
	if !s.SiblingAccess {
		refuse(sc.ReasonSiblingOff)
		return
	}
	s.mu.Lock()
	registered := s.hosts[h.id] == h
	s.mu.Unlock()
	if !registered || !h.siblingReady() || p.Target == h.id {
		refuse(sc.ReasonNotAllowed)
		return
	}
	h.mu.Lock()
	old, open := h.links[ch], h.dialled()
	h.mu.Unlock()
	if old != nil {
		old.shut([]byte(sc.ReasonProtocolError))
		refuse(sc.ReasonProtocolError)
		return
	}
	// A machine has only so many dials open or under way (hostDials). One it closed while its
	// target was still being looked for counts until the lookup ends, so dialling and closing
	// in a loop starts no more lookups than dialling alone.
	if open >= hostDials {
		refuse(sc.ReasonTooManyChannels)
		return
	}
	if h.dialing.Add(1) > hostDials {
		h.dialing.Add(-1)
		refuse(sc.ReasonTooManyChannels)
		return
	}
	src := s.newLink(h)
	if !h.addLink(src, ch) {
		h.dialing.Add(-1)
		src.held.end()
		refuse(sc.ReasonHostGone)
		return
	}
	go func() {
		defer h.dialing.Add(-1)
		s.connectLink(src, p.Target)
	}()
}

// connectLink finds the target of a dialled link and joins the two ends.
func (s *Server) connectLink(src *link, target string) {
	h := src.host
	ctx, cancel := context.WithTimeout(context.Background(), 2*meshDial)
	defer cancel()
	route, err := s.Devices.Route(ctx, target)
	if err != nil || route == nil || route.Owner != h.owner {
		// One answer for "not connected" and "not yours", as for browsers.
		src.shut([]byte(sc.ReasonTargetOffline))
		return
	}
	open, _ := json.Marshal(map[string]any{"v": 1, "sibling": h.id, "pattern": "IK"})
	if route.Pod.ID == s.pod.ID {
		t := s.local(target, route.Gen)
		switch {
		case t == nil || t.owner != h.owner:
			src.shut([]byte(sc.ReasonTargetOffline))
			return
		case t == h || !t.siblingReady():
			src.shut([]byte(sc.ReasonNotAllowed))
			return
		}
		dst := s.newLink(t)
		if !t.addLink(dst, 0) {
			dst.held.end()
			src.shut([]byte(sc.ReasonTargetOffline))
			return
		}
		dst.wire(func(kind byte, payload []byte) error { return h.frame(src.ch, kind, payload) }, src.farGone)
		if !src.wire(func(kind byte, payload []byte) error { return t.frame(dst.ch, kind, payload) }, dst.farGone) {
			return
		}
		// The target learns who is calling from the relay, and checks it against the key the
		// handshake proves. It goes ahead of whatever the caller has already sent.
		if t.frame(dst.ch, sc.KindOpen, open) != nil {
			src.shut([]byte(sc.ReasonHostGone))
			return
		}
		go src.writer()
		go dst.writer()
		return
	}
	up, err := s.mesh.open(ctx, route, meshLink, target, h.id, "")
	if err != nil {
		reason := sc.ReasonTargetOffline
		if status.Code(err) == codes.PermissionDenied {
			reason = sc.ReasonNotAllowed
		}
		src.shut([]byte(reason))
		return
	}
	// A send that fails says only that the stream has ended. How it ended, with the target's
	// reason or with none, is pumpLink's to read: shutting the link from here could get in
	// ahead of a reason that has already arrived.
	if !src.wire(func(kind byte, payload []byte) error {
		_ = up.send(append([]byte{kind}, payload...))
		return nil
	},
		func(reason []byte) {
			_ = up.send(append([]byte{sc.KindClose}, reason...))
			up.finish()
		}) {
		return
	}
	go src.writer()
	s.pumpLink(context.Background(), src, func(context.Context) ([]byte, error) { return up.recv() })
	up.close()
}

// dropLinks ends every machine-to-machine channel of a machine that went away.
func (h *hostConn) dropLinks() {
	h.mu.Lock()
	links := make([]*link, 0, len(h.links))
	for _, l := range h.links {
		links = append(links, l)
	}
	h.mu.Unlock()
	for _, l := range links {
		l.shut([]byte(sc.ReasonHostGone))
	}
}
