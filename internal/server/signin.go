package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"
)

// FeatureRemoveEndsSignIn makes removing a machine end its sign-in, not only its enrolment
// (issue #106). It is server-wide and off unless OUTPOST_FEATURE_REMOVE_ENDS_SIGNIN turns it
// on. With it off nothing here runs: no session is recorded, listed or ended, and a removed
// machine is told only that it was removed, as before.
//
// With it on:
//   - the relay records the identity provider's session (the token's sid) each machine signs
//     in with, at enrolment, on connect and on every host.auth;
//   - removing a machine lists its session as ended, in the same transaction as the removal.
//     A listed session cannot enrol a machine the account does not already have, nor prove a
//     key other than the one a machine already proved;
//   - the relay ends the session in Keycloak (KeycloakAdmin.EndHostSession) unless another of
//     the account's machines, or another client, is still on it. A session it could not end
//     is tried again by the housekeeping sweep;
//   - the removed machine is told whether its sign-in was ended or is shared (removedEnded,
//     removedKept), and a current agent forgets its sign-in, revoking it unless it is shared.
const FeatureRemoveEndsSignIn = "remove_ends_signin"

// HostSessions is an Authenticator that also names the identity provider's session a host
// token belongs to. Without it no session is known and nothing is listed.
type HostSessions interface {
	HostSession(ctx context.Context, token string) (owner, sid string, err error)
}

// FencedSession is a session listed when a machine signed in with it was removed.
type FencedSession struct {
	Owner, SessionID string
	RemovedAt        time.Time
	// EndedAt is when the identity provider confirmed it ended; nil until then.
	EndedAt *time.Time
}

// signinStore keeps the sessions machines sign in with, and the ones listed as ended.
type signinStore interface {
	// NoteSession records the session owner's device id signs in with. A device that is not
	// enrolled to owner is left alone.
	NoteSession(ctx context.Context, owner, id, sid string) error
	// RemoveFencing removes owner's device as Remove does and, in the same transaction, lists
	// the session recorded for it. sid is that session, "" when none was recorded.
	RemoveFencing(ctx context.Context, owner, id string) (found bool, sid string, err error)
	// Fenced reports whether owner's session sid is listed.
	Fenced(ctx context.Context, owner, sid string) (bool, error)
	// SessionDevices counts owner's machines recorded on sid.
	SessionDevices(ctx context.Context, owner, sid string) (int, error)
	// PendingSessions are listed sessions not yet ended in the identity provider, oldest first.
	PendingSessions(ctx context.Context, limit int) ([]FencedSession, error)
	// SessionEnded records that the identity provider no longer has the session.
	SessionEnded(ctx context.Context, owner, sid string, at time.Time) error
	// DropEndedSessions forgets the listings of sessions ended before t.
	DropEndedSessions(ctx context.Context, before time.Time) (int, error)
}

// How a removed machine is told about its sign-in: the reason of close code 4403, or the
// RemovedHeader of a 403 on connect. A plain removal (the switch off, or no session known)
// carries neither, and an agent then keeps its sign-in, as before.
const (
	removedPlain = "device removed"
	// removedEnded: the sign-in was this machine's alone. The agent revokes its refresh token
	// and forgets it.
	removedEnded = "device removed; sign-in ended"
	// removedKept: another of the account's machines shares the sign-in. The agent forgets it
	// without revoking it, which would sign the other machine out too.
	removedKept = "device removed; sign-in kept"
	// RemovedHeader is set on the 403 a removed machine is answered with on connect.
	RemovedHeader     = "Outpost-Removed"
	removedHeaderEnd  = "ended"
	removedHeaderKeep = "kept"
)

// fenceKeep is how long a session stays listed after Keycloak confirmed it ended. A browser
// sitting that approved it can approve another machine into a session with the same id until
// the sitting ends (SSO Session Max, 10 hours in the outpost realm), and whether a refresh token
// from before stays dead then is not yet confirmed. The listing outlives any such sitting.
var fenceKeep = 10*time.Hour + 15*time.Minute

// sessionSweepEvery is how often listed sessions not yet ended are tried again.
var sessionSweepEvery = 10 * time.Minute

// fencedEnrolMessage refuses enrolment with a listed session. The browser sitting that approved
// the sign-in would approve the next one into the same session, so it is signed out first.
const fencedEnrolMessage = "this sign-in belonged to a machine that was removed from your Outpost account, so it cannot add one. " +
	"Sign out of Outpost in your browser, then run `outpost-host enrol --force` to sign in again."

func (s *Server) endsSignIn() bool { return s.Features.On(FeatureRemoveEndsSignIn) }

// hostToken checks a host token and, while the switch is on, names its session.
func (s *Server) hostToken(ctx context.Context, token string) (owner, sid string, err error) {
	if hs, ok := s.Auth.(HostSessions); ok && s.endsSignIn() {
		return hs.HostSession(ctx, token)
	}
	owner, err = s.Auth.HostToken(ctx, token)
	return owner, "", err
}

// noteSession takes the session h signs in with, and records it on the device once the
// connection speaks for it (Server.proven): a connection that has not proved the device's key
// may be another machine using its id, and must not change what the device is recorded on.
func (s *Server) noteSession(ctx context.Context, h *hostConn, sid string) {
	if sid == "" {
		return
	}
	if old := h.sid.Load(); old == nil || *old != sid {
		h.sid.Store(&sid)
		h.sidRecorded.Store(false)
	}
	s.recordSession(ctx, h)
}

// recordSession writes h's session to its device, once, when h speaks for the device.
func (s *Server) recordSession(ctx context.Context, h *hostConn) {
	sid := h.sessionID()
	if sid == "" || h.sidRecorded.Load() || !s.proven(h) {
		return
	}
	if err := s.Devices.NoteSession(ctx, h.owner, h.id, sid); err != nil {
		s.logf("host %s: recording its sign-in: %v", h.id, err)
		return
	}
	h.sidRecorded.Store(true)
}

// fencedSession reports whether owner's session sid is listed.
func (s *Server) fencedSession(ctx context.Context, owner, sid string) (bool, error) {
	if sid == "" || !s.endsSignIn() {
		return false, nil
	}
	return s.Devices.Fenced(ctx, owner, sid)
}

// removedMarker is what a removed machine on session sid is told: removedEnded,
// removedKept or removedPlain.
func (s *Server) removedMarker(ctx context.Context, owner, sid string) string {
	if sid == "" || !s.endsSignIn() {
		return removedPlain
	}
	fenced, err := s.Devices.Fenced(ctx, owner, sid)
	if err != nil || !fenced {
		return removedPlain
	}
	n, err := s.Devices.SessionDevices(ctx, owner, sid)
	switch {
	case err != nil:
		return removedPlain
	case n > 0:
		return removedKept
	}
	return removedEnded
}

func removedHeaderValue(marker string) string {
	switch marker {
	case removedEnded:
		return removedHeaderEnd
	case removedKept:
		return removedHeaderKeep
	}
	return ""
}

// refuseRemovedConnect answers a machine that is not enrolled with 403, marked when its
// session was listed by a removal.
func (s *Server) refuseRemovedConnect(w http.ResponseWriter, r *http.Request, owner, sid string) {
	if v := removedHeaderValue(s.removedMarker(r.Context(), owner, sid)); v != "" {
		w.Header().Set(RemovedHeader, v)
	}
	// 403 tells the agent to stop and ask for `outpost-host enrol`, not to retry.
	http.Error(w, "this device is not enrolled to this account", http.StatusForbidden)
}

// fencedKeyChange reports whether h, signed in with a listed session, is proving a key other
// than the one its device already proved: the removed machine's token taking a sibling's id.
func (s *Server) fencedKeyChange(ctx context.Context, h *hostConn, pub []byte) (bool, error) {
	sid := h.sessionID()
	if sid == "" || !s.endsSignIn() {
		return false, nil
	}
	dev, err := s.Devices.Get(ctx, h.id)
	if err != nil {
		return false, err
	}
	if dev == nil || dev.Owner != h.owner || dev.NoisePub == nil || bytes.Equal(dev.NoisePub, pub) {
		return false, nil
	}
	return s.fencedSession(ctx, h.owner, sid)
}

// Outcomes of ending a listed session, as counted in relayStats.signinEnded.
const (
	signinEnded = iota
	signinShared
	signinFailed
	signinUnconfigured
	signinOutcomes
)

var signinOutcomeNames = [signinOutcomes]string{"ended", "shared", "failed", "unconfigured"}

// Why a listed session was refused, as counted in relayStats.signinRefused.
const (
	refusedEnrol = iota
	refusedKey
	refusedKinds
)

var refusedKindNames = [refusedKinds]string{"enrol", "key"}

// endSession ends owner's listed session sid in Keycloak, unless another of the account's
// machines is still recorded on it or another client is in it. It stays listed either way.
func (s *Server) endSession(ctx context.Context, owner, sid string) {
	if s.Keycloak == nil {
		s.stats.signinEnded[signinUnconfigured].Add(1)
		return
	}
	n, err := s.Devices.SessionDevices(ctx, owner, sid)
	if err != nil {
		s.stats.signinEnded[signinFailed].Add(1)
		s.logf("ending a removed machine's sign-in: %v", err)
		return
	}
	if n > 0 {
		s.stats.signinEnded[signinShared].Add(1)
		return
	}
	outcome, err := s.Keycloak.EndHostSession(ctx, owner, sid)
	switch {
	case err != nil:
		s.stats.signinEnded[signinFailed].Add(1)
		s.logf("ending a removed machine's sign-in: %v", err)
	case outcome == sessionShared:
		s.stats.signinEnded[signinShared].Add(1)
	default:
		s.stats.signinEnded[signinEnded].Add(1)
		if err := s.Devices.SessionEnded(ctx, owner, sid, time.Now().UTC()); err != nil {
			s.logf("recording an ended sign-in: %v", err)
		}
	}
}

// sweepSessions tries again to end listed sessions, and forgets those ended long enough ago.
func (s *Server) sweepSessions(ctx context.Context) {
	if !s.endsSignIn() {
		return
	}
	if s.Keycloak != nil {
		pending, err := s.Devices.PendingSessions(ctx, 100)
		if err != nil {
			s.logf("listing sign-ins to end: %v", err)
		}
		for _, p := range pending {
			if ctx.Err() != nil {
				return
			}
			s.endSession(ctx, p.Owner, p.SessionID)
		}
	}
	if _, err := s.Devices.DropEndedSessions(ctx, time.Now().Add(-fenceKeep)); err != nil && !errors.Is(err, context.Canceled) {
		s.logf("forgetting ended sign-ins: %v", err)
	}
}

func (h *hostConn) sessionID() string {
	if p := h.sid.Load(); p != nil {
		return *p
	}
	return ""
}
