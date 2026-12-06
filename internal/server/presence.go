package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Whether a person is using Outpost, as each of their clients says.
//
// A phone alert is held back while the person can see the request in an app. An open socket
// does not show that: a tab in the background or the desktop app in the tray keeps its socket
// for hours. So each client reports its own state straight to the server as a short lease,
// over HTTP, which works the same whichever socket the client uses, and when it talks to a
// machine without the relay at all (the desktop app and the agent beside it). A client that
// crashes, sleeps or goes offline stops renewing, and its lease runs out.
//
// Machines take no part: a lease is a fact about the account, and a machine is not trusted
// with one.

// The states a client can report. Only PresenceActive holds a phone alert back.
const (
	// PresenceActive: the window is showing and focused, and had input lately.
	PresenceActive = "active"
	// PresenceNearby: not active, but the person is at this computer. Desktop app only.
	PresenceNearby = "nearby"
	// PresenceAway: anything else. Also what no lease, or an expired one, means.
	PresenceAway = "away"
)

// leaseTTL is how long a lease stands without being renewed. Clients renew every 15 seconds,
// so two renewals can be lost.
var leaseTTL = 45 * time.Second

// Lease is what one client last said of the person at it.
type Lease struct {
	Owner string
	// Client is the reporting window or app installation: a UUID it made up and keeps.
	Client string
	// Kind is "web", "desktop" or "ios".
	Kind  string
	State string
	// Seen: the client tells the server which requests it showed the person (alerts.go). One
	// from before that is taken at its word that whoever is using it sees everything.
	Seen bool
	// Notices: the client shows operator notices (operator.notice). One from before that
	// shows none, so an operator alert goes to the phone whoever is using it.
	Notices bool
}

// Leased is what the clients of an account holding a lease in one state have in common.
type Leased struct {
	// Held: at least one client holds an unexpired lease in the state.
	Held bool
	// Seen and Notices: every such client says so (Lease.Seen, Lease.Notices).
	Seen, Notices bool
}

// putPresence takes a client's lease. The time it runs out is counted from when it arrived
// here: the client's clock is never used. Reporting away gives the lease up.
//
// Only the account's own web, desktop and iOS clients may report (ClientToken). A token another
// client was issued, which the MCP service forwards, cannot say a person is here.
func (s *Server) putPresence(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		Client  string `json:"client"`
		Kind    string `json:"kind"`
		State   string `json:"state"`
		Seen    bool   `json:"seen"`
		Notices bool   `json:"notices"`
	}
	// Fields this server does not know are let through: a newer client must not lose its lease
	// to an older server.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body) != nil {
		http.Error(w, "invalid presence", http.StatusBadRequest)
		return
	}
	l := Lease{Owner: owner, Client: strings.ToLower(body.Client), Kind: body.Kind, State: body.State, Seen: body.Seen, Notices: body.Notices}
	switch {
	case !uuidPattern.MatchString(l.Client):
		http.Error(w, "client must be a UUID", http.StatusBadRequest)
		return
	case l.Kind != "web" && l.Kind != "desktop" && l.Kind != "ios":
		http.Error(w, "kind must be web, desktop or ios", http.StatusBadRequest)
		return
	case l.State != PresenceActive && l.State != PresenceNearby && l.State != PresenceAway:
		http.Error(w, "state must be active, nearby or away", http.StatusBadRequest)
		return
	// A browser tab or a phone cannot know that someone is at the computer but not in Outpost.
	case l.State == PresenceNearby && l.Kind != "desktop":
		http.Error(w, "only the desktop app reports nearby", http.StatusBadRequest)
		return
	}
	var err error
	if l.State == PresenceAway {
		err = s.Devices.DropLease(r.Context(), owner, l.Client)
	} else {
		err = s.Devices.SetLease(r.Context(), l, leaseTTL)
	}
	switch {
	case errors.Is(err, errAccountDeleted):
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case err != nil:
		http.Error(w, "storage error", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
