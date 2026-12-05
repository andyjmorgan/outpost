package main

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/usersock"
)

// hostBridge is /desktop/host: the window's path to the host agent on this computer that does
// not go through the relay. The window opens a socket here and speaks to the agent exactly as it
// would through the relay (an open frame, the Noise handshake, sealed records); this passes each
// message on to the agent's own socket and back. It only ever sees ciphertext: the channel's
// keys are the window's and the agent's.
//
// A browser cannot put a header on a socket, so this path cannot ask for X-Outpost-Desktop as
// the app's others do. It relies on the Host and Origin checks, and asks for the Origin outright:
// every browser sends one on a socket. A socket does carry cookies, so it asks for the launch
// key too: the agent's socket is the user's alone, and without the key this port would open it
// to every other account on the computer. None of this is what keeps a stranger out. The agent
// trusts a key it knows or the owner's sign-in token, as it does through the relay.
func (s *server) hostBridge(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != s.origin {
		http.Error(w, "wrong origin", http.StatusForbidden)
		return
	}
	if !s.hasKey(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	self := s.self()
	if self.Host == nil || self.Host.socket == "" {
		http.Error(w, "the host agent is not running on this computer", http.StatusServiceUnavailable)
		return
	}
	sock, err := net.DialTimeout("unix", self.Host.socket, 2*time.Second)
	if err != nil {
		http.Error(w, "the host agent could not be reached: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer sock.Close()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(usersock.MaxFrame)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Agent to window. When the agent hangs up, so does the socket.
	go func() {
		defer cancel()
		for {
			frame, err := usersock.ReadFrame(sock)
			if err != nil {
				_ = ws.Close(websocket.StatusNormalClosure, "")
				return
			}
			// A window that stops reading must not hold the agent's frames up for ever.
			wctx, done := context.WithTimeout(ctx, 10*time.Second)
			err = ws.Write(wctx, websocket.MessageBinary, frame)
			done()
			if err != nil {
				return
			}
		}
	}()
	// Window to agent.
	for {
		kind, frame, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageBinary {
			_ = ws.Close(websocket.StatusUnsupportedData, "")
			return
		}
		if usersock.WriteFrame(sock, frame) != nil {
			return
		}
	}
}
