package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Handler is the server's routes.
func (s *Server) Handler() http.Handler {
	if err := s.Start(); err != nil {
		s.logf("starting: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.Auth.Public()) })
	mux.HandleFunc("GET /api/v1/features", s.listFeatures)
	mux.HandleFunc("GET /api/v1/groups", s.listGroups)
	mux.HandleFunc("POST /api/v1/groups", s.createGroup)
	mux.HandleFunc("PATCH /api/v1/groups/{id}", s.renameGroup)
	mux.HandleFunc("DELETE /api/v1/groups/{id}", s.deleteGroup)
	mux.HandleFunc("PUT /api/v1/groups/order", s.setGroupOrder)
	mux.HandleFunc("PUT /api/v1/groups/{id}/folded", s.setGroupFolded)
	mux.HandleFunc("PUT /api/v1/groups/members/{host}/{session}", s.setGroupMember)
	mux.HandleFunc("DELETE /api/v1/groups/members/{host}/{session}", s.removeGroupMember)
	mux.HandleFunc("GET /api/v1/features/options", s.getFeatureOptions)
	mux.HandleFunc("PUT /api/v1/features/options/{name}", s.putFeatureOption)
	mux.HandleFunc("GET /api/v1/agents/stable-prompt", agentStablePrompt)
	mux.HandleFunc("GET /api/v1/hosts", s.listHosts)
	mux.HandleFunc("GET /api/v1/timers", s.listTimers)
	mux.HandleFunc("POST /api/v1/devices/enrol", s.enrolDevice)
	mux.HandleFunc("PATCH /api/v1/devices/{id}", s.renameDevice)
	mux.HandleFunc("DELETE /api/v1/devices/{id}", s.removeDevice)
	mux.HandleFunc("PUT /api/v1/devices/{id}/level", s.setLevel)
	mux.HandleFunc("GET /api/v1/devices/{id}/agent-update", s.agentUpdate)
	mux.HandleFunc("GET /api/v1/access-events", s.listAccess)
	mux.HandleFunc("PUT /api/v1/push/installations/{id}", s.pushInstallation)
	// A signed-in installation must still be able to withdraw a saved token
	// when the operator has paused registration and delivery.
	mux.HandleFunc("DELETE /api/v1/push/installations/{id}", s.pushInstallation)
	mux.HandleFunc("PUT /api/v1/presence", s.putPresence)
	mux.HandleFunc("POST /api/v1/alerts/seen", s.alertSeen)
	mux.HandleFunc("DELETE /api/v1/account", s.deleteAccount)
	mux.HandleFunc("GET /api/v1/preferences", s.getPreferences)
	mux.HandleFunc("PUT /api/v1/preferences", s.putPreferences)
	mux.HandleFunc("GET /api/v1/mcp-access", s.getMCPAccess)
	mux.HandleFunc("GET /api/v1/shapes", s.listShapes)
	mux.HandleFunc("POST /api/v1/shapes", s.reportShapes)
	mux.HandleFunc("POST /api/v1/auth/token", s.exchangeToken)
	mux.HandleFunc("GET /api/v1/hosts/connect", s.hostSocket)
	// A client's one socket, with a channel per machine (clientmux.go, docs/contract.md section 14). The
	// socket per machine of API v1 (POST /api/v1/ws-ticket, GET /api/v1/clients/connect) is gone.
	mux.HandleFunc("POST "+sc.TicketPath, s.newTicket)
	mux.HandleFunc("GET "+sc.ConnectPath, s.muxSocket)
	if s.Features.On(FeatureGitHub) {
		s.registerGitHub(mux)
	}
	if s.Auth.Public().Dev {
		return sameOrigin(mux)
	}
	return mux
}

// sameOrigin refuses a request a page from another origin sent. Without sign-in every request
// acts for the one account, so any web page open on the same computer could otherwise write
// to the loopback listener. A request without an Origin header is not from a browser's
// cross-origin fetch (or is a same-origin GET), and passes.
//
// It also refuses a request made to any name but this computer's own. Comparing Origin with
// Host is not enough alone: a page on a name its owner then points at 127.0.0.1 (DNS rebinding)
// sends both as that name, and they match. The listener is loopback-only, so a request that
// names anything else did not come from someone who typed its address.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "this server answers only on localhost", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost reports whether a Host header names this computer: localhost or a loopback
// address, with or without a port.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// jsonRequest refuses a body that is not declared as JSON. A browser sends another page's form
// or text/plain post without asking first, but must ask before sending application/json, and
// this server never says yes. So a page elsewhere cannot write through a browser, even where
// no sign-in is needed (development) or a browser one day attaches credentials on its own.
func jsonRequest(w http.ResponseWriter, r *http.Request) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// relayClient authenticates a request that only lists machines, opens a socket or reads the
// Outpost MCP setting or GitHub discovery: the web client, or the MCP service forwarding another client's token
// when the server allows it.
func (s *Server) relayClient(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := s.Auth.RelayToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	return owner, s.activeAccount(w, r, owner)
}

// relayCaller authenticates as relayClient does, and also says whose token it was: app is true
// for the account's own app (the web client's token: a browser, the desktop app, the iOS app)
// and false for a token another client was issued, which the MCP service forwards. A token
// only RelayToken accepts is the second kind.
func (s *Server) relayCaller(w http.ResponseWriter, r *http.Request) (owner string, app, ok bool) {
	if owner, err := s.Auth.ClientToken(r.Context(), bearer(r)); err == nil {
		return owner, true, s.activeAccount(w, r, owner)
	}
	owner, ok = s.relayClient(w, r)
	return owner, false, ok
}

// client authenticates a browser request by its bearer token.
func (s *Server) client(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := s.Auth.ClientToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	return owner, s.activeAccount(w, r, owner)
}

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.relayClient(w, r)
	if !ok {
		return
	}
	devices, err := s.Devices.List(r.Context(), owner)
	if err != nil {
		s.logf("listing devices: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	type row struct {
		Device
		Online      bool       `json:"online"`
		ConnectedAt *time.Time `json:"connectedAt,omitempty"`
		// HostKey is the key the machine proved, or for an agent from before host.prove the key
		// it announced. Browsers pin it the first time they see it.
		HostKey string `json:"hostKey,omitempty"`
		// Level is what the machine's agents may do to the account's other machines, and Access
		// where that stands: waiting, update, changed or applied (accessState).
		Level  string `json:"level"`
		Access string `json:"access"`
	}
	rows := make([]row, 0, len(devices))
	now := time.Now()
	// Everything here is read from the store, so every process gives the same answer whichever
	// one holds the machine's socket.
	for _, d := range devices {
		rw := row{Device: d, Level: currentLevel(d.Level), Access: accessState(d, now)}
		if d.Live {
			rw.Online, rw.ConnectedAt = true, d.LiveSince
			if d.Proof == ProofStateOK && len(d.NoisePub) == 32 {
				rw.HostKey = hex.EncodeToString(d.NoisePub)
			} else {
				rw.HostKey = d.AnnouncedKey
			}
		}
		rows = append(rows, rw)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	writeJSON(w, map[string]any{"hosts": rows})
}

func validDeviceID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// enrolDevice is what `outpost-host enrol` calls after the device sign-in: it ties the machine's
// id to the signed-in account, with the name the owner will see it under.
func (s *Server) enrolDevice(w http.ResponseWriter, r *http.Request) {
	owner, sid, err := s.hostToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.activeAccount(w, r, owner) {
		return
	}
	var body struct {
		DeviceID     string `json:"deviceId"`
		Name         string `json:"name"`
		OS           string `json:"os"`
		Arch         string `json:"arch"`
		AgentVersion string `json:"agentVersion"`
	}
	if !jsonRequest(w, r) {
		return
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body) != nil || !validDeviceID(body.DeviceID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var known *Device
	if sid != "" {
		if known, err = s.Devices.Get(r.Context(), body.DeviceID); err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
	}
	fenced, err := s.fencedSession(r.Context(), owner, sid)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if fenced {
		// A sign-in listed by a removal may enrol only a machine the account still has: a
		// sibling sharing it, enrolling again.
		if known == nil || known.Owner != owner {
			s.stats.signinRefused[refusedEnrol].Add(1)
			s.logf("refused an enrolment with the sign-in of a removed machine")
			http.Error(w, fencedEnrolMessage, http.StatusForbidden)
			return
		}
	}
	clip := func(v string) string { return v[:min(len(v), 64)] }
	err = s.Devices.Enrol(r.Context(), Device{ID: body.DeviceID, Owner: owner, Name: clip(strings.TrimSpace(body.Name)),
		OS: clip(body.OS), Arch: clip(body.Arch), AgentVersion: clip(body.AgentVersion)})
	switch {
	case errors.Is(err, ErrTooManyDevices):
		http.Error(w, fmt.Sprintf("this account already has %d machines: remove one under Machines in Outpost, then enrol this one again", maxDevices), http.StatusConflict)
	case errors.Is(err, ErrOtherOwner):
		// The same answer as a malformed request, so the reply does not single out an id that
		// another account holds.
		http.Error(w, "bad request", http.StatusBadRequest)
	case err != nil:
		s.logf("enrolling a device: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
	default:
		// A new machine is recorded on the session that enrolled it. One the account already has
		// keeps what it was recorded on until it connects and proves its key: enrolling an id
		// needs no key, so it must not move a sibling onto another session.
		if sid != "" && (known == nil || known.SessionID == "") {
			if err := s.Devices.NoteSession(r.Context(), owner, body.DeviceID, sid); err != nil {
				s.logf("recording an enrolment's sign-in: %v", err)
			}
		}
		s.directoryChanged(owner)
		name := clip(strings.TrimSpace(body.Name))
		if name == "" {
			name = body.DeviceID
		}
		writeJSON(w, map[string]string{"deviceId": body.DeviceID, "name": name})
	}
}

// removeDevice forgets a machine and drops its socket. The agent stops for good on 4403. With
// FeatureRemoveEndsSignIn on it also lists and ends the machine's sign-in (signin.go).
func (s *Server) removeDevice(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var found bool
	var sid string
	var err error
	if s.endsSignIn() {
		found, sid, err = s.Devices.RemoveFencing(r.Context(), owner, id)
	} else {
		found, err = s.Devices.Remove(r.Context(), owner, id)
	}
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	// The process that holds the machine's socket closes it: this one at once, another when
	// the store tells it, or at its next check of what it holds.
	s.mu.Lock()
	h := s.hosts[id]
	s.mu.Unlock()
	if h != nil && h.owner == owner {
		s.revoke(h)
	}
	// The removal reaches the owner's other machines in the same step: their next snapshot
	// leaves this one out.
	s.directoryChanged(owner)
	if sid != "" {
		// Off the request: Keycloak may be slow, and the listing already refuses the session.
		// The sweep tries again whatever this does not finish.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.endSession(ctx, owner, sid)
		}()
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxDisplayName is the longest name a machine can be renamed to, in characters.
const maxDisplayName = 64

// renameDevice sets the name the owner sees for a machine. An empty name goes back to the
// machine's own. Only the web client may: renaming is an account change.
func (s *Server) renameDevice(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		DisplayName *string `json:"displayName"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body) != nil || body.DisplayName == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(*body.DisplayName)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxDisplayName || strings.ContainsFunc(name, unicode.IsControl) {
		http.Error(w, "a name is at most 64 characters, without control characters", http.StatusBadRequest)
		return
	}
	found, err := s.Devices.Rename(r.Context(), owner, r.PathValue("id"), name)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	s.directoryChanged(owner)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newTicket(w http.ResponseWriter, r *http.Request) {
	owner, app, ok := s.relayCaller(w, r)
	if !ok {
		return
	}
	// Only the account's own app says what kind of client it is (ticket.client).
	clientType := ticketOutside
	if app {
		clientType = classifyClient(r, "")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	t := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(t))
	if err := s.Devices.NewTicket(r.Context(), hash[:], owner, clientType, ticketTTL); err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"ticket": t})
}

// exchangeToken is the web client's token endpoint (see TokenExchanger).
func (s *Server) exchangeToken(w http.ResponseWriter, r *http.Request) {
	ex, ok := s.Auth.(TokenExchanger)
	if !ok {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	status, body, err := ex.ExchangeToken(r.Context(), r.PostForm)
	if err != nil {
		s.logf("token exchange: %v", err)
		http.Error(w, "the sign-in service is unreachable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(body)
}
