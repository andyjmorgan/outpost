package server

import (
	"net/http"
	"strings"
	"sync/atomic"
)

// The ticket's type is what the account's own app says it is. It has no bearing on
// authentication, but an app's open socket holds phone alerts back (hasApp), so a client that
// is not the app is never asked: see ticket.client.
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

// Why a machine's socket was closed by the relay, as counted in relayStats.closes.
const (
	closedFenced = iota
	closedRevoked
	closedRestarting
	closedSilent
	closedKeyHeld
	closeReasons
)

var closeReasonNames = [closeReasons]string{"fenced", "revoked", "restarting", "silent", "key_held"}

// What the periodic check had to put right because no event had, as counted in
// relayStats.corrections.
const (
	correctedFenced = iota
	correctedRevoked
	correctedDirectory
	correctionKinds
)

var correctionNames = [correctionKinds]string{"fenced", "revoked", "directory"}

// What became of a removed machine's sign-in, as counted in relayStats.signIns: the identity
// provider ended its session, the session was left because something else uses it, the call
// failed, or a token from an ended session was refused.
const (
	signInEndedNow = iota
	signInShared
	signInFailed
	signInRefused
	signInOutcomes
)

var signInOutcomeNames = [signInOutcomes]string{"ended", "shared", "failed", "refused"}

func meshKind(kind string) int {
	if kind == meshLink {
		return 1
	}
	return 0
}

// relayStats counts what several processes do between them. It is always kept, and exported
// when telemetry is on. Mesh numbers are counted at the process that opened the channel, so
// their sum over processes counts each channel and frame once.
type relayStats struct {
	// meshChannels are the channels open now, by kind (client, link).
	meshChannels [2]atomic.Int64
	// meshOpens are the attempts to open one, by kind and by whether it failed.
	meshOpens [2][2]atomic.Int64
	// meshMessages and meshBytes are the frames carried, out to the other process and in from it.
	meshMessages, meshBytes [2]atomic.Int64
	closes                  [closeReasons]atomic.Int64
	corrections             [correctionKinds]atomic.Int64
	// muxChannels are the channels open now on clients' v2 sockets at this process, and
	// muxDials the attempts to open one: answered, and refused.
	muxChannels atomic.Int64
	muxDials    [2]atomic.Int64
	// listens is how often the event listener started: once, plus once for each time it lost
	// its connection.
	listens atomic.Int64
	// A drain's outcome: machines that moved before the time was up and those closed at the
	// end, and the same for clients whose machine is elsewhere.
	drainMoved, drainClosed, drainClientsLeft, drainClientsClosed atomic.Int64
	// alertsHeld are the alerts that waited for an app to say the person saw them, by how
	// that ended (alerts.go).
	alertsHeld [heldOutcomes]atomic.Int64
	// alertsKept are the requests the person was shown and that were kept until answered, by
	// how that ended.
	alertsKept [keptOutcomes]atomic.Int64
	// shed are the new sockets refused near the memory limit, by kind (machine, client).
	shed [shedKinds]atomic.Int64
	// signIns is what became of removed machines' sign-ins (signin.go).
	signIns [signInOutcomes]atomic.Int64
}
