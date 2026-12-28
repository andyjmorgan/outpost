package peer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// DirectoryFile is where the directory cache is kept, next to peers.json.
const DirectoryFile = "directory.json"

// Sibling is another machine on the owner's account, as the control plane's directory lists it.
// Siblings live only in the Directory, never among the key records in peers.json: those expire,
// show up in grants and the peers command, and are trusted through auth.token, none of which
// applies.
type Sibling struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	// NoisePub is the sibling's proven Noise static public key, hex.
	NoisePub string `json:"noisePub"`
	// Level is what the sibling's agents may do to this machine: view or steer (terminal, in a
	// cache an older agent wrote, is read as steer).
	Level string `json:"level"`
}

// directoryState is directory.json.
type directoryState struct {
	// Owner and DeviceID key the cache: a file written for another account or device is
	// ignored.
	Owner          string `json:"owner"`
	DeviceID       string `json:"deviceId"`
	Revision       int64  `json:"revision"`
	AgentMigration bool   `json:"agentMigration,omitempty"`
	OpenCode       bool   `json:"openCode,omitempty"`
	Pi             bool   `json:"pi,omitempty"`
	SessionReply   bool   `json:"sessionReply,omitempty"`
	Inbox          bool   `json:"inbox,omitempty"`
	StartRetry     bool   `json:"startRetry,omitempty"`
	CLIAutoUpdate  bool   `json:"cliAutoUpdate,omitempty"`
	// MCPUsage and WarmCompaction are kept from the snapshot for a host that still reads them.
	// This host does not. The server always sends both true.
	MCPUsage       bool      `json:"mcpUsage,omitempty"`
	WarmCompaction bool      `json:"warmCompaction,omitempty"`
	LocalMCP       bool      `json:"localMcp"`
	SiblingAccess  bool      `json:"siblingAccess"`
	Siblings       []Sibling `json:"siblings"`
	AppliedAt      time.Time `json:"appliedAt"`
}

// ErrDirectoryOwner: a snapshot for another account.
var ErrDirectoryOwner = errors.New("the directory snapshot is for another account")

// Directory is this machine's copy of the account's machine directory: each sibling's proven key
// and level, and the control plane's switches. It is replaced in full by each snapshot, kept in
// Dir (empty: memory only) so it survives restarts, and wiped on enrolment.
//
// Ready says whether the current connection has received its snapshot; until it has, nothing
// may rely on the cache, since a machine removed while this one was offline may still be in it.
type Directory struct {
	Dir      string
	Owner    string
	DeviceID string
	// Changed, when set, hears which siblings changed level or key or went away with each
	// snapshot applied, after the cache has the new state.
	Changed func(deviceIDs []string)

	mu    sync.Mutex
	st    *directoryState
	ready bool
	// trusted is what a trusted browser vouched for (SetTrusted), by device id. The snapshot
	// comes from the control plane in the clear, so by itself it opens nothing: a sibling
	// counts only while it is here too, under the same key, and at no more than this level.
	trusted map[string]Machine
}

// SetTrusted replaces the machines a trusted browser vouched for (Store.Machines) and returns
// the ones whose key or level changed or that are gone, for whoever closes their channels.
func (d *Directory) SetTrusted(list []Machine) (changed []string) {
	next := make(map[string]Machine, len(list))
	for _, m := range list {
		next[m.DeviceID] = m
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, old := range d.trusted {
		if now, ok := next[id]; !ok || now != old {
			changed = append(changed, id)
		}
	}
	d.trusted = next
	return changed
}

// vouched is s as far as a browser vouched for it: nothing unless its key is the one the browser
// gave, and at the lower of the two levels. d.mu is held.
func (d *Directory) vouched(s Sibling) (Sibling, bool) {
	m, ok := d.trusted[s.DeviceID]
	if !ok || m.NoisePub != s.NoisePub || !knownLevel(m.Level) {
		return Sibling{}, false
	}
	if levelRank(m.Level) < levelRank(s.Level) {
		s.Level = m.Level
	}
	return s, true
}

// Named lists every machine the control plane's directory names, vouched for or not, for
// showing: one a browser has yet to confirm is there to be told so, not to be reached.
func (d *Directory) Named() []Sibling {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return nil
	}
	return slices.Clone(d.st.Siblings)
}

// Listed reports whether the control plane's directory names the machine at all, vouched for
// or not: the difference between a machine that is not there and one a browser has yet to
// confirm.
func (d *Directory) Listed(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return false
	}
	return slices.ContainsFunc(d.st.Siblings, func(s Sibling) bool { return s.DeviceID == id })
}

// Load reads the cache kept on disk, if it is this account's and device's.
func (d *Directory) Load() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(d.Dir, DirectoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st directoryState
	if json.Unmarshal(data, &st) != nil || st.Owner != d.Owner || st.DeviceID != d.DeviceID {
		// Another account's or device's cache, or a broken one: start empty and wait for a
		// snapshot.
		return nil
	}
	d.st = &st
	return nil
}

// Apply replaces the cache with a snapshot (conn.DirectorySink) and tells Changed.
func (d *Directory) Apply(p wire.DirectorySnapshotParams) error {
	changed, err := d.Update(p)
	if len(changed) > 0 && d.Changed != nil {
		d.Changed(changed)
	}
	return err
}

// Update replaces the cache with a snapshot, whatever its revision: a lower one comes from a
// restored database and is still the current truth. It returns the siblings whose level or key
// changed or that are gone (all of them when machine-to-machine access was turned off), for
// whoever needs to close their channels.
func (d *Directory) Update(p wire.DirectorySnapshotParams) (changed []string, err error) {
	if p.Owner != d.Owner {
		return nil, ErrDirectoryOwner
	}
	st := &directoryState{Owner: d.Owner, DeviceID: d.DeviceID, Revision: p.Revision, LocalMCP: p.LocalMCP,
		AgentMigration: wire.Val(p.AgentMigration, false),
		OpenCode:       p.OpenCode != nil && *p.OpenCode,
		Pi:             p.Pi != nil && *p.Pi,
		SessionReply:   wire.Val(p.SessionReply, false),
		Inbox:          wire.Val(p.Inbox, false),
		StartRetry:     wire.Val(p.StartRetry, false),
		CLIAutoUpdate:  wire.Val(p.CLIAutoUpdate, false),
		MCPUsage:       p.MCPUsage != nil && *p.MCPUsage,
		WarmCompaction: p.WarmCompaction != nil && *p.WarmCompaction,
		SiblingAccess:  p.SiblingAccess && p.Relay != nil && *p.Relay, Siblings: []Sibling{}, AppliedAt: time.Now().UTC()}
	seen := map[string]bool{}
	for _, s := range p.Siblings {
		pub, err := hex.DecodeString(s.NoisePub)
		if err != nil || len(pub) != 32 || s.DeviceID == "" || s.DeviceID == d.DeviceID || seen[s.DeviceID] || !knownLevel(string(s.Level)) {
			continue
		}
		seen[s.DeviceID] = true
		st.Siblings = append(st.Siblings, Sibling{DeviceID: s.DeviceID, Name: s.Name, NoisePub: hex.EncodeToString(pub), Level: machineLevel(string(s.Level))})
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st != nil {
		// Turning machine-to-machine access off closes every sibling's channels.
		off := d.st.SiblingAccess && !st.SiblingAccess
		for _, old := range d.st.Siblings {
			i := slices.IndexFunc(st.Siblings, func(s Sibling) bool { return s.DeviceID == old.DeviceID })
			if off || i < 0 || st.Siblings[i].NoisePub != old.NoisePub || st.Siblings[i].Level != old.Level {
				changed = append(changed, old.DeviceID)
			}
		}
	}
	// The snapshot is the truth whether or not it reaches the disk: a cache that failed to save
	// is only stale after a restart, and a restart waits for a fresh snapshot anyway.
	d.st, d.ready = st, true
	if err := d.save(st); err != nil {
		return changed, fmt.Errorf("kept in memory only: %w", err)
	}
	return changed, nil
}

func knownLevel(l string) bool {
	return machineLevel(l) != ""
}

func (d *Directory) save(st *directoryState) error {
	if d.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(d.Dir, DirectoryFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Disconnected marks the cache as not confirmed by the control plane: the next connection must
// send a snapshot before it is relied on again.
func (d *Directory) Disconnected() {
	d.mu.Lock()
	d.ready = false
	d.mu.Unlock()
}

// wakeReadyWait is how long a due wake set by another machine waits for this connection's
// snapshot (it follows the key proof, moments after connecting).
var wakeReadyWait = 30 * time.Second

// WaitReady waits up to wait for this connection's snapshot.
func (d *Directory) WaitReady(wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for !d.Ready() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// Ready reports whether this connection's snapshot has arrived.
func (d *Directory) Ready() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready
}

// Sibling returns the machine the control plane's directory lists under the key pub, or nil,
// vouched for or not: it answers "is this a machine's key", not "may it come in".
func (d *Directory) Sibling(pub []byte) *Sibling {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return nil
	}
	for _, s := range d.st.Siblings {
		if k, err := hex.DecodeString(s.NoisePub); err == nil && bytes.Equal(k, pub) {
			cp := s
			return &cp
		}
	}
	return nil
}

// Siblings lists the siblings a browser vouched for, each at the level it may use.
func (d *Directory) Siblings() []Sibling {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return nil
	}
	out := make([]Sibling, 0, len(d.st.Siblings))
	for _, s := range d.st.Siblings {
		if v, ok := d.vouched(s); ok {
			out = append(out, v)
		}
	}
	return out
}

// Switches are the control plane's switches from the last snapshot (both off before one).
func (d *Directory) Switches() (localMCP, siblingAccess bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return false, false
	}
	return d.st.LocalMCP, d.st.SiblingAccess
}

// OpenCodeEnabled reports the account's Labs setting from the current connection.
func (d *Directory) OpenCodeEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.OpenCode
}

// AgentMigrationEnabled requires a fresh snapshot on the current connection.
func (d *Directory) AgentMigrationEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.AgentMigration
}

// PiEnabled reports the account's Labs setting from the current connection.
func (d *Directory) PiEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.Pi
}

// Revision is the last applied snapshot's revision (0 before one).
func (d *Directory) Revision() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return 0
	}
	return d.st.Revision
}

// WipeDirectory forgets the directory cache in dir: enrolling again starts from the control
// plane's next snapshot.
func WipeDirectory(dir string) error {
	err := os.Remove(filepath.Join(dir, DirectoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Prove answers the control plane's host.prove for this machine's static key
// (securechannel.ProveMAC), bound to its device id and the account it is enrolled to.
func Prove(static noise.DHKey, deviceID, owner string, p wire.HostProveParams) (*wire.HostProveResult, error) {
	nonce, nerr := hex.DecodeString(p.Nonce)
	eph, eerr := hex.DecodeString(p.Ephemeral)
	if nerr != nil || eerr != nil || len(nonce) < 16 || len(nonce) > 64 || len(eph) != 32 {
		return nil, errors.New("bad host.prove params")
	}
	mac, err := sc.ProveMAC(static.Private, static.Public, eph, nonce, deviceID, owner)
	if err != nil {
		return nil, err
	}
	return &wire.HostProveResult{PublicKey: hex.EncodeToString(static.Public), MAC: hex.EncodeToString(mac)}, nil
}

// SiblingByID returns the sibling with device id as far as a browser vouched for it (its level
// the lower of the browser's and the directory's), or nil.
func (d *Directory) SiblingByID(id string) *Sibling {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st == nil {
		return nil
	}
	for _, s := range d.st.Siblings {
		if s.DeviceID == id {
			if v, ok := d.vouched(s); ok {
				return &v
			}
			return nil
		}
	}
	return nil
}

// CanWake says whether whoever set a wake or schedule (as rpc.Caller.Stored recorded it) may
// still have it fire: a named agent on this machine always may; a sibling while its level
// still lets it steer; the Outpost MCP key while it is trusted to steer. dir may be nil.
func CanWake(store *Store, dir *Directory) func(stored string) bool {
	return func(stored string) bool {
		c := rpc.ParseStored(stored)
		switch c.Kind {
		case rpc.CallerLocal:
			return true
		case rpc.CallerSibling:
			// Judged by this connection's snapshot, never the cache: the machine may have been
			// lowered or removed while this one was offline.
			if dir == nil || !dir.WaitReady(wakeReadyWait) {
				return false
			}
			s := dir.SiblingByID(c.ID)
			return s != nil && levelRank(s.Level) >= 2
		}
		rec := store.Lookup(c.ID)
		return rec != nil && rec.Has(ScopeSteer) && rec.Active(time.Now())
	}
}

// SessionReplyEnabled reports the account's Session replies Labs setting from the current
// connection.
func (d *Directory) SessionReplyEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.SessionReply
}

// StartRetryEnabled reports the account's start_retry Labs setting from the current connection:
// a CLI that did not start in time is started once more before its turn fails.
func (d *Directory) StartRetryEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.StartRetry
}

// CLIAutoUpdateEnabled reports the account's cli_auto_update Labs setting from the current
// connection: the machine updates its CLIs by itself only while it is on.
func (d *Directory) CLIAutoUpdateEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.CLIAutoUpdate
}

// InboxEnabled reports the account's Inbox Labs setting from the current connection: named
// agents are offered the question tools only while it is on.
func (d *Directory) InboxEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && d.st != nil && d.st.Inbox
}

// ScheduleAuthority holds work until a sibling's current connection grants are known.
func ScheduleAuthority(store *Store, dir *Directory) func(string) (bool, bool) {
	can := CanWake(store, dir)
	return func(stored string) (bool, bool) {
		c := rpc.ParseStored(stored)
		if c.Kind != rpc.CallerSibling {
			return can(stored), true
		}
		if dir == nil {
			return false, false
		}
		dir.mu.Lock()
		defer dir.mu.Unlock()
		if !dir.ready || dir.st == nil {
			return false, false
		}
		for _, sibling := range dir.st.Siblings {
			if sibling.DeviceID == c.ID {
				v, ok := dir.vouched(sibling)
				return ok && levelRank(v.Level) >= 2, true
			}
		}
		return false, true
	}
}
