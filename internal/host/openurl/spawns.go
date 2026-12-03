package openurl

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"time"
)

// EnvToken carries a spawn's secret: the helper must present it, and it must belong to the
// spawned process the caller descends from. Never logged, never sent upstream.
const EnvToken = "OUTPOST_OPEN_URL_TOKEN"

// MaxDepth bounds the walk from the caller up its parents.
const MaxDepth = 32

// unboundTTL drops a token whose spawn never reported a pid (the spawn failed).
const unboundTTL = 2 * time.Minute

// spawn is one process the agent started that may open login links.
type spawn struct {
	token  string
	hint   string // claude:<sessionId>, codex, terminal:<id>, process:<id>
	pid    int
	start  uint64 // the process's start time, so a reused pid never matches
	minted time.Time
}

// ErrRefused: the caller is not a process the agent spawned, or its token does not match.
var ErrRefused = errors.New("refused")

// Mint makes a token for a process about to be spawned for hint; put it in the child's
// environment as EnvToken and Bind it once the pid is known. Nil-safe ("" when links are off).
func (s *Service) Mint(hint string) string {
	if s == nil {
		return ""
	}
	b := make([]byte, 24) // 192 bits
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if s.byToken == nil {
		s.byToken, s.byPID = map[string]*spawn{}, map[int]*spawn{}
	}
	s.byToken[token] = &spawn{token: token, hint: hint, minted: s.now()}
	return token
}

// TokenEnv is the environment entry for token (none when links are off).
func TokenEnv(token string) map[string]*string {
	if token == "" {
		return nil
	}
	return map[string]*string{EnvToken: &token}
}

// Bind records the spawned process of token. Nil-safe.
func (s *Service) Bind(token string, pid int) {
	if s == nil || token == "" || pid <= 0 {
		return
	}
	_, start, err := s.parent(pid)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sp := s.byToken[token]
	if sp == nil {
		return
	}
	if sp.pid != 0 {
		delete(s.byPID, sp.pid)
	}
	sp.pid, sp.start = pid, start
	s.byPID[pid] = sp
}

// Revoke forgets token. Nil-safe.
func (s *Service) Revoke(token string) {
	if s == nil || token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sp := s.byToken[token]; sp != nil {
		delete(s.byToken, token)
		if s.byPID[sp.pid] == sp {
			delete(s.byPID, sp.pid)
		}
	}
}

// RevokePID forgets the token of the spawned process pid (it exited). Nil-safe.
func (s *Service) RevokePID(pid int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	sp := s.byPID[pid]
	s.mu.Unlock()
	if sp != nil {
		s.Revoke(sp.token)
	}
}

// Active is how many tokens are live.
func (s *Service) Active() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byToken)
}

// Known reports whether token is live.
func (s *Service) Known(token string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.byToken[token]
	return ok
}

// sweepLocked drops tokens never bound in time and spawns whose process is gone (a detached
// daemon has no exit hook).
func (s *Service) sweepLocked() {
	now := s.now()
	for token, sp := range s.byToken {
		switch {
		case sp.pid == 0 && now.Sub(sp.minted) > unboundTTL:
			delete(s.byToken, token)
		case sp.pid != 0:
			if _, start, err := s.parent(sp.pid); err != nil || start != sp.start {
				delete(s.byToken, token)
				delete(s.byPID, sp.pid)
			}
		}
	}
}

func (s *Service) parent(pid int) (int, uint64, error) {
	if s.Parent != nil {
		return s.Parent(pid)
	}
	return procParent(pid)
}

// Ancestry is pid and its parents, nearest first, as the kernel reports them (at most MaxDepth).
func (s *Service) Ancestry(pid int) []int {
	out := []int{}
	for i := 0; i < MaxDepth && pid > 1; i++ {
		out = append(out, pid)
		ppid, _, err := s.parent(pid)
		if err != nil {
			break
		}
		pid = ppid
	}
	return out
}

// Verify finds the spawned process the peer descends from (the nearest one) and checks that the
// presented token is that spawn's. It returns the spawn's hint (the attribution, from the agent's
// own records) and the caller's ancestry.
func (s *Service) Verify(peer int, token string) (string, []int, error) {
	if peer <= 0 {
		return "", nil, fmt.Errorf("%w: the caller's process is unknown", ErrRefused)
	}
	chain := s.Ancestry(peer)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	for _, pid := range chain {
		sp := s.byPID[pid]
		if sp == nil {
			continue
		}
		if _, start, err := s.parent(pid); err != nil || start != sp.start {
			continue // a reused pid
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(sp.token)) != 1 {
			return "", chain, fmt.Errorf("%w: the token is not the one given to the session the caller runs under", ErrRefused)
		}
		return sp.hint, chain, nil
	}
	return "", chain, fmt.Errorf("%w: the caller was not started by a session the agent spawned", ErrRefused)
}

// PeerOf is the pid of the process at the other end of a unix socket, from the kernel (or the
// Peer hook).
func (s *Service) PeerOf(c net.Conn) (int, error) {
	if s != nil && s.Peer != nil {
		return s.Peer(c)
	}
	return peerPID(c)
}

// Attribute finds the spawned process the process pid descends from (the nearest one), with no
// token: the caller's ancestry alone, as the kernel reports it. It returns that spawn's hint and
// the caller's ancestry. Nil-safe (refused).
func (s *Service) Attribute(pid int) (string, []int, error) {
	if s == nil {
		return "", nil, fmt.Errorf("%w: no spawns are tracked", ErrRefused)
	}
	if pid <= 0 {
		return "", nil, fmt.Errorf("%w: the caller's process is unknown", ErrRefused)
	}
	chain := s.Ancestry(pid)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	for _, p := range chain {
		sp := s.byPID[p]
		if sp == nil {
			continue
		}
		if _, start, err := s.parent(p); err != nil || start != sp.start {
			continue // a reused pid
		}
		return sp.hint, chain, nil
	}
	return "", chain, fmt.Errorf("%w: the caller was not started by a process the agent spawned", ErrRefused)
}
