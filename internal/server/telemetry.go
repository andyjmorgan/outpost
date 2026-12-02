package server

import (
	"net/http"
	"strings"
	"sync/atomic"
)

// The ticket's type is a display hint. It has no bearing on authentication.
// Keep only a fixed category, never the raw user agent.
// A native app can also set the header on the WebSocket upgrade. Browsers
// send their hint when requesting a ticket because WebSocket has no headers API.
func classifyClient(r *http.Request, ticketType string) string {
	switch typ := r.Header.Get("X-Outpost-Client"); typ {
	case "ios", "browser":
		return typ
	}
	if ticketType != "" && ticketType != "other" {
		return ticketType
	}
	if strings.HasPrefix(strings.ToLower(r.UserAgent()), "mozilla/") {
		return "browser"
	}
	return "other"
}

type clientCounts struct {
	Users   int
	Sockets int
}

type connections struct {
	Users   int
	Devices int
	Clients map[string]clientCounts
}

func (s *Server) connections() connections {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := connections{Devices: len(s.hosts), Clients: map[string]clientCounts{"browser": {}, "ios": {}, "other": {}}}
	// A browser can open channels to several devices, and one account can use both apps.
	users := make(map[string]map[string]bool)
	for _, h := range s.hosts {
		h.mu.Lock()
		for _, client := range h.clients {
			seen := users[h.owner]
			if seen == nil {
				seen = make(map[string]bool)
				users[h.owner] = seen
			}
			n := c.Clients[client.clientType]
			n.Sockets++
			if !seen[client.clientType] {
				seen[client.clientType] = true
				n.Users++
			}
			c.Clients[client.clientType] = n
		}
		h.mu.Unlock()
	}
	c.Users = len(users)
	return c
}

type stream int

const (
	controlIn stream = iota
	controlOut
	relayIn
	relayOut
	streamCount
)

// Each successful WebSocket read or write adds to one of four fixed OTLP series.
type relayTraffic [streamCount]struct {
	messages atomic.Int64
	bytes    atomic.Int64
}

func (t *relayTraffic) record(path stream, size int) {
	if t == nil { // export is disabled
		return
	}
	t[path].messages.Add(1)
	t[path].bytes.Add(int64(size))
}
