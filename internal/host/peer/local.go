package peer

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/usersock"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// ServeLocal accepts clients on this computer until ctx ends: the desktop app, over a socket
// only this user can open (usersock). Each connection carries one channel, the same one a
// browser opens through the relay: an open frame, the Noise handshake, then sealed JSON-RPC.
//
// The socket is not what a client is trusted by. Everything this user runs can open it, agent
// sessions included, and they must not become the machine's owner by doing so: a key is known
// already (KK) or presents the owner's identity token (IK), exactly as through the relay.
//
// These channels are not the relay socket's. They stay open while it reconnects, and this side
// needs no relay at all once a key is known. (The web client still asks the relay for its list
// of machines before it connects.)
func (t *Table) ServeLocal(ctx context.Context, ln net.Listener) {
	go t.sweep(ctx)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			t.logf("local clients: accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go t.serveLocal(ctx, c)
	}
}

// localWriteTimeout is how long one frame may take to reach a client on this computer.
const localWriteTimeout = 10 * time.Second

// localPeers is the channels of clients on this computer.
func (t *Table) localPeers() []*Peer {
	t.mu.Lock()
	defer t.mu.Unlock()
	peers := make([]*Peer, 0, len(t.locals))
	for p := range t.locals {
		peers = append(peers, p)
	}
	return peers
}

// LocalClients is how many trusted clients on this computer have a channel open.
func (t *Table) LocalClients() int {
	n := 0
	for _, p := range t.localPeers() {
		if p.rec.Load() != nil {
			n++
		}
	}
	return n
}

// serveLocal runs one connection's channel. A frame is its kind, then its payload, as a browser
// sends them to the relay.
func (t *Table) serveLocal(ctx context.Context, c net.Conn) {
	defer c.Close()
	first, err := usersock.ReadFrame(c)
	if err != nil || len(first) < 1 || first[0] != sc.KindOpen {
		return
	}
	pctx, cancel := context.WithCancel(ctx)
	var wmu sync.Mutex
	p := &Peer{t: t, in: make(chan frame, inboundQueue), kill: make(chan string, 1), ctx: pctx, cancel: cancel,
		out: func(kind byte, payload []byte) error {
			wmu.Lock()
			defer wmu.Unlock()
			// A client that stops reading must not hold up whoever is writing to it: the lock
			// is also what a notification to every client waits on. Give up on it and hang up.
			_ = c.SetWriteDeadline(time.Now().Add(localWriteTimeout))
			err := usersock.WriteFrame(c, append([]byte{kind}, payload...))
			if err != nil {
				c.Close()
			}
			return err
		}}
	t.mu.Lock()
	if t.locals == nil {
		t.locals = map[*Peer]struct{}{}
	}
	t.locals[p] = struct{}{}
	t.mu.Unlock()
	read := make(chan struct{})
	go func() {
		defer close(read)
		for {
			f, err := usersock.ReadFrame(c)
			if err != nil || len(f) < 1 || f[0] == sc.KindClose {
				p.close("gone")
				return
			}
			select {
			case p.in <- frame{f[0], f[1:]}:
			default:
				// As on the relay socket: a dropped record would desynchronise the cipher.
				p.close(sc.ReasonBackpressure)
				return
			}
		}
	}()
	p.serve(first[1:])
	// The channel's last frame says why it closed. Closing the connection outright can discard
	// it before the client reads it, so finish writing and give the client a moment to hang up.
	if uc, ok := c.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
		select {
		case <-read:
		case <-time.After(time.Second):
		}
	}
}
