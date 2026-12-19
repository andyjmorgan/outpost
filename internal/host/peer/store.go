// Package peer is the host's side of clients' encrypted channels: the host's Noise identity,
// the client keys this machine trusts, and the table that turns the relay socket's opaque
// frames into one JSON-RPC endpoint per client.
//
// Trust is decided here, on the machine. A client key is trusted when its owner proves, with a
// token signed by the identity provider and bound to that key, that they are the account this
// machine was enrolled to. The control plane relays the proof and cannot make one.
package peer

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/filelock"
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
	// LastUsed is when a browser's key last opened a channel (a delegated key keeps its own in Grant).
	LastUsed time.Time `json:"lastUsed,omitempty"`
	// Grant is set on the key of the owner's Outpost MCP service, which a trusted browser
	// turned on here (mcp.set), rather than on a browser of the owner's own.
	Grant *Grant `json:"grant,omitempty"`
}

// MCPGrantID names the one delegated key a machine keeps: its owner's Outpost MCP key. Grants
// from before it (one per MCP sign-in, each time-boxed) carry other ids and are dropped.
const MCPGrantID = "outpost-mcp"

// Grant marks a delegated key. It lasts until a trusted browser turns MCP off or changes it.
type Grant struct {
	ID       string    `json:"id"`
	LastUsed time.Time `json:"lastUsed"`
	// By is the browser that applied it.
	By string `json:"by"`
}

// Has reports whether the key holds scope.
func (r *Record) Has(scope string) bool { return slices.Contains(r.Scopes, scope) }

func (r *Record) clone() *Record {
	cp := *r
	cp.Scopes = slices.Clone(r.Scopes)
	if r.Grant != nil {
		g := *r.Grant
		cp.Grant = &g
	}
	return &cp
}

// BrowserIdle is how long a browser's key is kept without a channel. It matches the sign-in's own
// idle limit: a browser away that long signs in again anyway, and is trusted again when it does.
var BrowserIdle = 30 * 24 * time.Hour

// Active reports whether the key may still be used at now.
func (r *Record) Active(now time.Time) bool {
	if r.Grant == nil {
		seen := r.LastUsed
		if seen.IsZero() {
			seen = r.AddedAt
		}
		return now.Before(seen.Add(BrowserIdle))
	}
	return r.Grant.ID == MCPGrantID
}

type state struct {
	// Owner is the account the keys below were trusted for. Keys outlive an enrolment on disk;
	// they must not outlive it in effect (see BindOwner).
	Owner string    `json:"owner,omitempty"`
	Peers []*Record `json:"peers"`
	// MCPRevision is the last Outpost MCP setting revision applied here.
	MCPRevision int64 `json:"mcpRevision,omitempty"`
	// Machines are the owner's other machines this one may talk to, as a trusted browser last
	// set them (machines.set).
	Machines []Machine `json:"machines,omitempty"`
}

// Machine is another of the owner's machines as a trusted browser vouched for it: the key the
// browser itself pinned for it, and what its agents may do here. The control plane's directory
// names machines too, but it is not believed for either: it only says who is connected, and
// may lower or remove one.
type Machine struct {
	DeviceID string `json:"deviceId"`
	NoisePub string `json:"noisePub"` // hex
	Level    string `json:"level"`
}

// Machines lists the machines a browser vouched for.
func (s *Store) Machines() (out []Machine) {
	_ = s.update(func(st *state) error {
		out = slices.Clone(st.Machines)
		return nil
	})
	return out
}

// SetMachines replaces the machines a browser vouched for.
func (s *Store) SetMachines(list []Machine) error {
	return s.update(func(st *state) error {
		st.Machines = slices.Clone(list)
		return nil
	})
}

// BindOwner ties the store to the account this machine is enrolled to, and reports how many keys
// it dropped. Every key here was trusted because its holder proved to be that account (or was
// turned on by one who had). When the machine is enrolled to a different account, those keys,
// the MCP key among them, would still open channels with all their scopes if the relay routed
// them here; they are forgotten instead, and the new account's browsers are trusted as they sign
// in. A store from before this records the owner and keeps its keys: there is nothing to
// compare them with.
func (s *Store) BindOwner(owner string) (dropped int, err error) {
	if owner == "" {
		return 0, nil
	}
	err = s.update(func(st *state) error {
		if st.Owner != "" && st.Owner != owner {
			dropped = len(st.Peers)
			st.Peers, st.MCPRevision, st.Machines = nil, 0, nil
		}
		st.Owner = owner
		return nil
	})
	return dropped, err
}

func (s *Store) mcpRevision() (rev int64) {
	_ = s.update(func(st *state) error {
		rev = st.MCPRevision
		return nil
	})
	return rev
}

// mcpRecord is the MCP key's record, or nil.
func (s *Store) mcpRecord() (out *Record) {
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			if r.Grant != nil && r.Active(time.Now()) {
				out = r.clone()
			}
		}
		return nil
	})
	return out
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
	if err := filelock.Lock(lock); err != nil {
		return err
	}
	defer filelock.Unlock(lock)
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
	if key, err := readKey(path); err == nil {
		s.key = key
		return *key, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return noise.DHKey{}, err
	}
	// First use. The agent and the CLI can both get here at once, so creating the key happens
	// under the store's lock: whoever comes second reads the first one's key. The key is written
	// to a temporary file and renamed into place, so noise.json only ever appears whole, and an
	// existing noise.json is never replaced.
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return noise.DHKey{}, err
	}
	lock, err := os.OpenFile(filepath.Join(s.Dir, "peers.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return noise.DHKey{}, err
	}
	defer lock.Close()
	if err := filelock.Lock(lock); err != nil {
		return noise.DHKey{}, err
	}
	defer filelock.Unlock(lock)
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
	data, _ := json.Marshal(keyFile{Private: hex.EncodeToString(kp.Private), Public: hex.EncodeToString(kp.Public)})
	tmp := path + ".tmp"
	if err := writeSynced(tmp, data); err != nil {
		os.Remove(tmp)
		return noise.DHKey{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return noise.DHKey{}, err
	}
	s.key = &kp
	return kp, nil
}

// writeSynced writes data to a new 0600 file at path and flushes it to disk, so a rename that
// follows can't leave an empty file after a crash.
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	return errors.Join(werr, serr, f.Close())
}

// Lookup returns the approved record for clientID, or nil.
func (s *Store) Lookup(clientID string) *Record {
	var out *Record
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			if r.ClientID == clientID {
				out = r.clone()
			}
		}
		return nil
	})
	return out
}

// List returns the trusted keys.
func (s *Store) List() (peers []Record) {
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			peers = append(peers, *r.clone())
		}
		return nil
	})
	return
}

// Add trusts a client key (again replaces the earlier record).
func (s *Store) Add(clientID string, pub []byte, name string, scopes []string) (*Record, error) {
	var rec Record
	err := s.update(func(st *state) error {
		st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool { return r.ClientID == clientID })
		r := &Record{ClientID: clientID, PublicKey: hex.EncodeToString(pub), Name: name, Scopes: scopes, AddedAt: time.Now().UTC()}
		st.Peers = append(st.Peers, r)
		rec = *r
		return nil
	})
	return &rec, err
}

// SetMCP makes key the machine's one delegated key, with scopes, and forgets every other grant,
// recording the setting's revision in the same write. It returns the client ids whose channels
// must close: any grant replaced or dropped. A browser's own key is never turned into a grant.
func (s *Store) SetMCP(pub []byte, name string, scopes []string, by string, revision int64) (*Record, []string, error) {
	clientID := sc.ClientID(pub)
	var rec Record
	var gone []string
	err := s.update(func(st *state) error {
		if slices.ContainsFunc(st.Peers, func(r *Record) bool { return r.ClientID == clientID && r.Grant == nil }) {
			return errBrowserGrant
		}
		st.MCPRevision = max(st.MCPRevision, revision)
		// The same key with the same scopes, and nothing else: leave it, and its channels, be.
		if grants := slices.DeleteFunc(slices.Clone(st.Peers), func(r *Record) bool { return r.Grant == nil }); len(grants) == 1 &&
			grants[0].ClientID == clientID && grants[0].Active(time.Now()) && slices.Equal(grants[0].Scopes, scopes) {
			rec = *grants[0].clone()
			return nil
		}
		gone = dropGrants(st)
		now := time.Now().UTC()
		r := &Record{ClientID: clientID, PublicKey: hex.EncodeToString(pub), Name: name, Scopes: scopes, AddedAt: now,
			Grant: &Grant{ID: MCPGrantID, LastUsed: now, By: by}}
		st.Peers = append(st.Peers, r)
		rec = *r
		return nil
	})
	return &rec, gone, err
}

// ClearGrants forgets every delegated key, recording the setting's revision in the same write,
// and returns their client ids.
func (s *Store) ClearGrants(revision int64) (gone []string, err error) {
	err = s.update(func(st *state) error {
		st.MCPRevision = max(st.MCPRevision, revision)
		gone = dropGrants(st)
		return nil
	})
	return gone, err
}

func dropGrants(st *state) (gone []string) {
	st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool {
		if r.Grant == nil {
			return false
		}
		gone = append(gone, r.ClientID)
		return true
	})
	return gone
}

// Use records that a key connected, which restarts its idle timer. It returns the record, or nil
// when the key is unknown or has run out (the record is then dropped).
func (s *Store) Use(clientID string, now time.Time) *Record {
	var out *Record
	_ = s.update(func(st *state) error {
		for _, r := range st.Peers {
			if r.ClientID != clientID {
				continue
			}
			if !r.Active(now) {
				st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool { return r.ClientID == clientID })
				return nil
			}
			if r.Grant != nil {
				r.Grant.LastUsed = now.UTC()
			} else {
				r.LastUsed = now.UTC()
			}
			out = r.clone()
		}
		return nil
	})
	return out
}

// Expire drops every grant from before the one MCP key, and every browser key unused for
// BrowserIdle, and returns their client ids.
func (s *Store) Expire(now time.Time) (gone []string) {
	_ = s.update(func(st *state) error {
		st.Peers = slices.DeleteFunc(st.Peers, func(r *Record) bool {
			if r.Active(now) {
				return false
			}
			gone = append(gone, r.ClientID)
			return true
		})
		return nil
	})
	return gone
}

// Revoke forgets a client key and reports whether there was one. The same browser is trusted
// again the next time its owner signs in on it: this ends a session, it does not ban a key.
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
