package server

import (
	"encoding/json"
	"sync"
	"time"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// linkQueue is how many frames may wait for one end of a machine-to-machine channel before it
// is closed: a slow machine fills its own queue, never the other machine's read loop.
const linkQueue = 256

// link is one end of a machine-to-machine channel: frames that arrive on channel ch of the
// machine it belongs to go, through its queue, to channel peerCh of peer.
type link struct {
	host   *hostConn // the machine this end is on
	ch     uint32
	peer   *hostConn
	peerCh uint32
	out    chan []byte // kind + payload, for peer
	done   chan struct{}
	once   sync.Once
	other  *link
}

func (l *link) writer() {
	for {
		select {
		case b := <-l.out:
			if l.peer.frame(l.peerCh, b[0], b[1:]) != nil {
				l.shut([]byte(sc.ReasonHostGone))
				return
			}
		case <-l.done:
			return
		}
	}
}

func (l *link) enqueue(kind byte, payload []byte) bool {
	select {
	case l.out <- append([]byte{kind}, payload...):
		return true
	case <-l.done:
		return true
	default:
		return false
	}
}

// shut ends the channel at both ends: each machine is told why, once.
func (l *link) shut(reason []byte) {
	for _, end := range []*link{l, l.other} {
		end.once.Do(func() {
			close(end.done)
			end.host.mu.Lock()
			if end.host.links[end.ch] == end {
				delete(end.host.links, end.ch)
			}
			end.host.mu.Unlock()
			go func() { _ = end.host.frame(end.ch, sc.KindClose, reason) }()
		})
	}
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
		l.once.Do(func() {
			close(l.done)
			h.mu.Lock()
			delete(h.links, ch)
			h.mu.Unlock()
		})
		l.other.shut(payload)
	case !l.enqueue(kind, payload):
		l.shut([]byte(sc.ReasonBackpressure))
	}
	return true
}

// dial opens a machine-to-machine channel for h on its channel ch, to the machine its frame
// names: CHECK 1. Both machines' connections must have proved their keys and been sent their
// directory, belong to one account, and the server's siblingAccess switch must be on. The
// relay forwards the channel's frames and reads none of them; the target checks every call
// (CHECK 2).
func (s *Server) dial(h *hostConn, ch uint32, payload []byte) {
	var p struct {
		Target string `json:"target"`
	}
	refuse := func(target, reason string) {
		_ = h.frame(ch, sc.KindClose, []byte(reason))
		if target != "" {
			s.recordAccess(h.owner, h.id, target, []AccessEvent{{At: time.Now(), Source: h.id, Method: "relay.dial", Outcome: "refused:" + reason, Count: 1}})
		}
	}
	if ch&sc.DialBit == 0 || json.Unmarshal(payload, &p) != nil || p.Target == "" || len(p.Target) > 128 {
		refuse("", sc.ReasonProtocolError)
		return
	}
	if !s.SiblingAccess {
		refuse(p.Target, sc.ReasonSiblingOff)
		return
	}
	s.mu.Lock()
	registered := s.hosts[h.id] == h
	t := s.hosts[p.Target]
	s.mu.Unlock()
	switch {
	case !registered || !h.siblingReady():
		refuse(p.Target, sc.ReasonNotAllowed)
		return
	case t == nil || t.owner != h.owner:
		// One answer for "not connected" and "not yours", as for browsers.
		refuse("", sc.ReasonTargetOffline)
		return
	case t == h || !t.siblingReady():
		refuse(p.Target, sc.ReasonNotAllowed)
		return
	}
	src := &link{host: h, ch: ch, peer: t, out: make(chan []byte, linkQueue), done: make(chan struct{})}
	dst := &link{host: t, peer: h, peerCh: ch, out: make(chan []byte, linkQueue), done: make(chan struct{}), other: src}
	src.other = dst
	t.mu.Lock()
	if t.clients == nil {
		t.mu.Unlock()
		refuse("", sc.ReasonTargetOffline)
		return
	}
	if t.links == nil {
		t.links = map[uint32]*link{}
	}
	t.nextID++
	dst.ch, src.peerCh = t.nextID, t.nextID
	t.links[dst.ch] = dst
	t.mu.Unlock()
	h.mu.Lock()
	if h.clients == nil {
		h.mu.Unlock()
		dst.shut([]byte(sc.ReasonHostGone))
		return
	}
	if h.links == nil {
		h.links = map[uint32]*link{}
	}
	if old := h.links[ch]; old != nil {
		h.mu.Unlock()
		old.shut([]byte(sc.ReasonProtocolError))
		dst.shut([]byte(sc.ReasonProtocolError))
		return
	}
	h.links[ch] = src
	h.mu.Unlock()
	go src.writer()
	go dst.writer()
	// The target learns who is calling from the relay, and checks it against the key the
	// handshake proves.
	open, _ := json.Marshal(map[string]any{"v": 1, "sibling": h.id, "pattern": "IK"})
	src.enqueue(sc.KindOpen, open)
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
