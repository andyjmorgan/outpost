// Package peer is the host's side of clients' encrypted channels: the host's Noise identity,
// the list of client keys this machine has approved, pairing, and the table that turns the
// relay socket's opaque frames into one JSON-RPC endpoint per client.
//
// Approval lives here, on the machine. A sign-in to the control plane lets a client reach this
// host's socket; only a key in this store lets it read or run anything.
package peer

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/flynn/noise"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Scopes a client key can hold. A key with no matching scope is refused; nothing is implied.
const (
	ScopeView     = "view"     // read sessions, history, files, git state, metrics
	ScopeSteer    = "steer"    // start, prompt, approve and stop sessions
	ScopeFiles    = "files"    // write files and manage worktrees
	ScopeTerminal = "terminal" // open shells and spawn processes
	ScopeAdmin    = "admin"    // anything not listed under another scope
)

// AllScopes is what a pairing grants unless told otherwise.
var AllScopes = []string{ScopeView, ScopeSteer, ScopeFiles, ScopeTerminal, ScopeAdmin}

// Record is one approved client key.
type Record struct {
	ClientID  string    `json:"clientId"`
	PublicKey string    `json:"publicKey"` // hex
	Name      string    `json:"name,omitempty"`
	Scopes    []string  `json:"scopes"`
	AddedAt   time.Time `json:"addedAt"`
}

// Has reports whether the key holds scope.
func (r *Record) Has(scope string) bool { return slices.Contains(r.Scopes, scope) }

// Pending is a key that completed a handshake but is not approved.
type Pending struct {
	ClientID  string    `json:"clientId"`
	PublicKey string    `json:"publicKey"`
	SeenAt    time.Time `json:"seenAt"`
}

type pairingToken struct {
	Hash      string    `json:"hash"` // sha256 of the token; the token itself is never stored
	Scopes    []string  `json:"scopes"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type state struct {
	Peers   []*Record      `json:"peers"`
	Pending []*Pending     `json:"pending,omitempty"`
	Tokens  []pairingToken `json:"pairingTokens,omitempty"`
}

// Store keeps the host key and the approved keys under Dir (peers.json and noise.json, both
// 0600). The running agent and the CLI share it through a lock file. An empty Dir keeps
// everything in memory, for tests.
type Store struct {
	Dir string

	mu  sync.Mutex
	mem state
	key *noise.DHKey
}

// ErrBadToken: the pairing token is unknown, used or expired.
var ErrBadToken = errors.New("pairing token is not valid")

const maxPending = 32

func (s *Store) update(fn func(st *state) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Dir == "" {
		return fn(&s.mem)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.Dir, "peers.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	path := filepath.Join(s.Dir, "peers.json")
	var st state
	before, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(before, &st); err != nil {
			return errors.New("peers.json is unreadable; refusing to overwrite it")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := fn(&st); err != nil {
		return err
	}
	after, err := json.MarshalIndent(st, "", "  ")
	if err != nil || string(after) == string(before) {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, after, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type keyFile struct {
	Private string `json:"private"`
	Public  string `json:"public"`
}

func readKey(path string) (*noise.DHKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f keyFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, errors.New("noise.json is unreadable; refusing to replace the host key")
	}
	priv, perr := hex.DecodeString(f.Private)
	pub, uerr := hex.DecodeString(f.Public)
	if perr != nil || uerr != nil || len(priv) != 32 || len(pub) != 32 {
		return nil, errors.New("noise.json is unreadable; refusing to replace the host key")
	}
	return &noise.DHKey{Private: priv, Public: pub}, nil
}

// Identity returns the host's Noise static key, creating it on first use.
func (s *Store) Identity() (noise.DHKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return *s.key, nil
	}
	if s.Dir == "" {
		kp, err := sc.GenerateKeypair()
		if err != nil {
			return noise.DHKey{}, err
		}
		s.key = &kp
		return kp, nil
	}
	path := filepath.Join(s.Dir, "noise.json")
	for range 2 {
		key, err := readKey(path)
		if err == nil {
			s.key = key
			return *key, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return noise.DHKey{}, err
		}
		kp, err := sc.GenerateKeypair()
		if err != nil {
			return noise.DHKey{}, err
		}
		if err := os.MkdirAll(s.Dir, 0o700); err != nil {
			return noise.DHKey{}, err
		}
		data, _ := json.Marshal(keyFile{Private: hex.EncodeToString(kp.Private), Public: hex.EncodeToString(kp.Public)})
		// O_EXCL: two processes starting at once must end up with the same key, so the loser
		// of the race goes round again and reads the winner's file.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return noise.DHKey{}, err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr != nil || cerr != nil {
			os.Remove(path)
			return noise.DHKey{}, errors.Join(werr, cerr)
		}
		s.key = &kp
		return kp, nil
	}
	return noise.DHKey{}, errors.New("could not create the host key")
}

// Lookup returns the approved record for clientID, or nil.
func (s *Store) Lookup(clientID string) *Record {
	var out *Record
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			if r.ClientID == clientID {
				cp := *r
				out = &cp
			}
		}
		return nil
	})
	return out
}

// List returns the approved and the pending keys.
func (s *Store) List() (peers []Record, pending []Pending) {
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			peers = append(peers, *r)
		}
		for _, p := range st.Pending {
			pending = append(pending, *p)
		}
		return nil
	})
	return
}

// NewToken mints a single-use pairing token. Only its hash is stored.
func (s *Store) NewToken(scopes []string, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	err := s.update(func(st *state) error {
		now := time.Now()
		st.Tokens = slices.DeleteFunc(st.Tokens, func(t pairingToken) bool { return now.After(t.ExpiresAt) })
		st.Tokens = append(st.Tokens, pairingToken{Hash: hex.EncodeToString(sum[:]), Scopes: scopes, ExpiresAt: now.Add(ttl).UTC()})
		return nil
	})
	return token, err
}

func approve(st *state, clientID string, pub []byte, name string, scopes []string) *Record {
	st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool { return r.ClientID == clientID })
	st.Pending = slices.DeleteFunc(st.Pending, func(p *Pending) bool { return p.ClientID == clientID })
	rec := &Record{ClientID: clientID, PublicKey: hex.EncodeToString(pub), Name: name, Scopes: scopes, AddedAt: time.Now().UTC()}
	st.Peers = append(st.Peers, rec)
	return rec
}

// Claim spends a pairing token and approves the key that presented it. The key has already
// been authenticated by the handshake; the token is what proves the person at the client is
// the person at this machine.
func (s *Store) Claim(token, clientID string, pub []byte, name string) (*Record, error) {
	sum := sha256.Sum256([]byte(token))
	want := hex.EncodeToString(sum[:])
	var rec *Record
	err := s.update(func(st *state) error {
		for i, t := range st.Tokens {
			if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(want)) != 1 {
				continue
			}
			st.Tokens = slices.Delete(st.Tokens, i, i+1) // spent either way
			if time.Now().After(t.ExpiresAt) {
				return ErrBadToken
			}
			cp := *approve(st, clientID, pub, name, t.Scopes)
			rec = &cp
			return nil
		}
		return ErrBadToken
	})
	if rec == nil && err == nil {
		err = ErrBadToken
	}
	return rec, err
}

// AddPending records a key that asked to pair, for approval by hand.
func (s *Store) AddPending(clientID string, pub []byte) {
	_ = s.update(func(st *state) error {
		st.Pending = slices.DeleteFunc(st.Pending, func(p *Pending) bool { return p.ClientID == clientID })
		st.Pending = append(st.Pending, &Pending{ClientID: clientID, PublicKey: hex.EncodeToString(pub), SeenAt: time.Now().UTC()})
		if len(st.Pending) > maxPending {
			st.Pending = st.Pending[len(st.Pending)-maxPending:]
		}
		return nil
	})
}

// Approve moves a pending key to the approved list.
func (s *Store) Approve(clientID, name string, scopes []string) error {
	return s.update(func(st *state) error {
		for _, p := range st.Pending {
			if p.ClientID == clientID {
				pub, err := hex.DecodeString(p.PublicKey)
				if err != nil {
					return err
				}
				approve(st, clientID, pub, name, scopes)
				return nil
			}
		}
		return errors.New("no pending client with that id")
	})
}

// Revoke removes an approved key; it reports whether there was one.
func (s *Store) Revoke(clientID string) (bool, error) {
	found := false
	err := s.update(func(st *state) error {
		n := len(st.Peers)
		st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool { return r.ClientID == clientID })
		found = len(st.Peers) != n
		return nil
	})
	return found, err
}
