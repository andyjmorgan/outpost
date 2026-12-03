package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func (s *Server) applePushOn() bool { return s.APNS != nil && s.Features.On(FeatureAPNS) }

func (s *Server) pushInstallation(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut && !s.applePushOn() {
		http.NotFound(w, r)
		return
	}
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	id := strings.ToLower(r.PathValue("id"))
	if !uuidPattern.MatchString(id) {
		http.Error(w, "installation ID must be a UUID", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodDelete {
		if err := s.Devices.unregisterPush(ctx, owner, id); err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		Token       string   `json:"token"`
		Environment string   `json:"environment"`
		Kinds       []string `json:"kinds"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF ||
		(body.Environment != "sandbox" && body.Environment != "production") ||
		body.Token == "" || len(body.Token) > 1024 {
		http.Error(w, "invalid push registration", http.StatusBadRequest)
		return
	}
	if _, err := hex.DecodeString(body.Token); err != nil {
		http.Error(w, "token must be hexadecimal", http.StatusBadRequest)
		return
	}
	if body.Kinds == nil {
		body.Kinds = []string{"approval", "question", "failed"}
	}
	if len(body.Kinds) == 0 || len(body.Kinds) > len(alertText) {
		http.Error(w, "choose at least one notification kind", http.StatusBadRequest)
		return
	}
	seen := map[string]bool{}
	for _, k := range body.Kinds {
		if _, ok := alertText[wire.Attention(k)]; !ok || seen[k] {
			http.Error(w, "invalid notification kinds", http.StatusBadRequest)
			return
		}
		seen[k] = true
	}
	err := s.Devices.registerPush(ctx, pushRegistration{Owner: owner, Installation: id, Topic: s.APNS.topic,
		Environment: body.Environment, Token: strings.ToLower(body.Token), Kinds: body.Kinds, RegisteredAt: time.Now().UTC()})
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushEnabled(h *hostConn) bool {
	if !s.applePushOn() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok, err := s.Devices.hasPush(ctx, h.owner, s.APNS.topic)
	return ok && err == nil
}

// An open app already receives the encrypted events. A connection to any of
// the account's machines counts. Background MCP clients do not display them.
func (s *Server) needsPush(host *hostConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts[host.id] != host {
		return false
	}
	for _, h := range s.hosts {
		if h.owner != host.owner {
			continue
		}
		h.mu.Lock()
		for _, c := range h.clients {
			if c.clientType == "browser" || c.clientType == "ios" {
				h.mu.Unlock()
				return false
			}
		}
		h.mu.Unlock()
	}
	return true
}

func (s *Server) queuePush(h *hostConn, msg *wire.Message) {
	if msg.IsRequest() || h.push == nil || !h.pushEnabled {
		return
	}
	var p wire.HostLifecycleParams
	dec := json.NewDecoder(bytes.NewReader(msg.Params))
	dec.DisallowUnknownFields()
	if len(msg.Params) > 512 || dec.Decode(&p) != nil || p.V != 1 || p.Seq <= h.lastPushSeq ||
		alertText[p.Attention] == "" || (p.SessionID != nil && !wire.IsOpaqueSessionID(*p.SessionID)) {
		return
	}
	if _, err := time.Parse(time.RFC3339Nano, p.At); err != nil {
		return
	}
	h.lastPushSeq = p.Seq
	if !s.needsPush(h) {
		return
	}
	select {
	case h.push <- p:
	default:
		s.logf("push queue full")
	}
}

// Each host has a bounded, ordered queue. Apple and slow devices never block
// the socket that carries the account's encrypted traffic.
func (s *Server) deliverPush(ctx context.Context, h *hostConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-h.push:
			targets, err := s.Devices.pushTargets(ctx, h.owner, s.APNS.topic, string(p.Attention))
			if err != nil {
				s.logf("could not load push registrations")
				continue
			}
			for _, target := range targets {
				if ctx.Err() != nil || !s.needsPush(h) {
					break
				}
				invalid, err := s.APNS.send(ctx, target, p)
				if err != nil {
					s.logf("sending Apple push: %v", err)
				}
				if invalid && s.Devices.expirePush(ctx, target) != nil {
					s.logf("could not expire push registration")
				}
			}
		}
	}
}
