package server

import (
	"bytes"
	"context"
	"net/http"
	"time"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Ending a removed machine's sign-in (FeatureRemoveEndsSignin).
//
// A machine signs in with a token from the identity provider, and the token lives as long as
// the provider's session behind it. Deleting the machine's record does not end that session, so
// without this the token would enrol the machine again, or another one. The relay keeps the
// session each machine signs in with (the token's sid). Removing the machine lists that session
// as ended, in the same step: a token from a listed session enrols nothing, connects as no
// machine but one recorded on that session, and changes no machine's key. The relay then has
// the identity provider end the session, unless another machine or another client is in it:
// two machines approved in one browser sitting share a session, and ending it would sign out
// the one that was kept.

// HostSignIn is what a host token says of the sign-in it came from.
type HostSignIn struct {
	Owner string
	// Session is the identity provider's session the token belongs to; "" when it names none.
	Session  string
	IssuedAt time.Time
}

// hostSignIns is an Authenticator that reads a host token's session (OIDCAuth).
type hostSignIns interface {
	HostSignIn(ctx context.Context, token string) (HostSignIn, error)
}

// hostSignIn validates a host token as Auth.HostToken does, and reads its session when the
// authenticator can tell.
func (s *Server) hostSignIn(ctx context.Context, token string) (HostSignIn, error) {
	a, ok := s.Auth.(hostSignIns)
	if !ok {
		owner, err := s.Auth.HostToken(ctx, token)
		return HostSignIn{Owner: owner}, err
	}
	in, err := a.HostSignIn(ctx, token)
	if err != nil {
		return HostSignIn{}, err
	}
	if !validSession(in.Session) {
		in.Session = ""
	}
	return in, nil
}

// validSession is a session id the relay keeps and puts in an admin address: Keycloak's are
// UUIDs. Anything else is treated as no session.
func validSession(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return id != "." && id != ".."
}

const (
	// endedSkew allows for the identity provider's clock and the database's differing.
	endedSkew = 30 * time.Second
	// sessionRetry is how long a listed session waits between tries at ending it, and
	// sessionSweep how often a process looks for ones that are due.
	sessionRetry = 5 * time.Minute
	sessionSweep = time.Minute
)

// signInEnded reports whether a host token is from a sign-in that ended with a removed machine.
func (s *Server) signInEnded(ctx context.Context, in HostSignIn) (bool, error) {
	if in.Session == "" {
		return false, nil
	}
	e, err := s.Devices.EndedSession(ctx, in.Owner, in.Session)
	if err != nil || e == nil {
		return false, err
	}
	// Once the identity provider has ended the session it refuses every token issued before.
	// A token issued since is from a new sign-in, which the provider put in a session with the
	// same id because it was approved in the same browser sitting.
	if e.EndedAt != nil && in.IssuedAt.After(e.EndedAt.Add(endedSkew)) {
		return false, nil
	}
	return s.featureFor(ctx, in.Owner, FeatureRemoveEndsSignin), nil
}

// refuseEnded answers a request whose sign-in ended with a removed machine. The header tells
// the agent to delete the sign-in it saved.
func refuseEnded(w http.ResponseWriter) {
	w.Header().Set(sc.SignInHeader, sc.SignInHeaderEnded)
	http.Error(w, "this machine was removed from the account and its sign-in ended: run `outpost-host enrol` on it to sign in again. "+
		"If you just signed in, sign out of Outpost in that browser, sign in and enrol again.", http.StatusForbidden)
}

// noteSession records the session a connection that speaks for its device signs in with.
func (s *Server) noteSession(ctx context.Context, h *hostConn) {
	session := h.session.Load()
	if session == nil || *session == "" {
		return
	}
	if err := s.Devices.NoteSession(ctx, h.owner, h.id, *session); err != nil {
		s.logf("host %s: recording its sign-in: %v", h.id, err)
	}
}

// keyHeldByEnded reports whether h, signed in from an ended session, proved a key other than
// the one its device has. The removed machine's token must not take a kept machine's id over.
func (s *Server) keyHeldByEnded(ctx context.Context, h *hostConn, pub []byte) (bool, error) {
	if !h.endedSession.Load() {
		return false, nil
	}
	dev, err := s.Devices.Get(ctx, h.id)
	if err != nil || dev == nil {
		// A device that has gone is ProveConn's to answer.
		return false, err
	}
	return dev.NoisePub != nil && !bytes.Equal(dev.NoisePub, pub), nil
}

// sessionEnded is called once a removal has listed owner's session: it tries the identity
// provider at once, and the sweep tries again if that fails.
func (s *Server) sessionEnded(owner, session string) {
	if session == "" || s.Keycloak == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s.endSession(ctx, EndedSession{Owner: owner, Session: session})
	}()
}

// endSessions has the identity provider end the listed sessions that are due a try, and drops
// the listings whose time is up.
func (s *Server) endSessions(ctx context.Context) {
	if err := s.Devices.ForgetEndedSessions(ctx); err != nil {
		s.logf("forgetting ended sign-ins: %v", err)
	}
	if s.Keycloak == nil {
		return
	}
	due, err := s.Devices.DueSessionEnds(ctx, 20, sessionRetry)
	if err != nil {
		s.logf("reading the sign-ins to end: %v", err)
		return
	}
	for _, e := range due {
		s.endSession(ctx, e)
	}
}

// endSession has the identity provider end one listed session, unless a machine that was not
// removed, or another client, still uses it. A machine whose session the relay has not seen
// counts as using it: ending the session would sign a kept machine out, while leaving it costs
// nothing the listing does not already refuse.
func (s *Server) endSession(ctx context.Context, e EndedSession) {
	if !s.featureFor(ctx, e.Owner, FeatureRemoveEndsSignin) {
		return
	}
	n, err := s.Devices.SessionMachines(ctx, e.Owner, e.Session)
	if err != nil {
		s.logf("ending a sign-in: %v", err)
		return
	}
	if n > 0 {
		s.stats.signIns[signInShared].Add(1)
		return
	}
	outcome, err := s.Keycloak.endOfflineSession(ctx, e.Owner, e.Session)
	if err != nil {
		s.stats.signIns[signInFailed].Add(1)
		s.logf("ending a removed machine's sign-in: %v", err)
		return
	}
	if outcome == sessionShared {
		s.stats.signIns[signInShared].Add(1)
		return
	}
	// A token issued before the session ended can still be presented until it expires.
	lifetime := s.AccessTokenLifetime
	if lifetime == 0 {
		lifetime = 24 * time.Hour
	}
	if err := s.Devices.MarkSessionEnded(ctx, e.Owner, e.Session, time.Now().Add(lifetime+endedSkew)); err != nil {
		s.logf("recording an ended sign-in: %v", err)
		return
	}
	s.stats.signIns[signInEndedNow].Add(1)
}
