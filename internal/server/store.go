package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Device is an enrolled machine: which account owns it, what to call it, and what it runs.
type Device struct {
	ID    string `json:"hostId"`
	Owner string `json:"-"`
	// Name is the label the owner chose at enrolment (the hostname unless they said otherwise).
	Name string `json:"name,omitempty"`
	// DisplayName is what the owner renamed it to in the web app. Enrolling again keeps it.
	DisplayName  string    `json:"displayName,omitempty"`
	OS           string    `json:"os,omitempty"`
	Arch         string    `json:"arch,omitempty"`
	AgentVersion string    `json:"agentVersion,omitempty"`
	EnrolledAt   time.Time `json:"enrolledAt"`
	// NoisePub is the machine's Noise static public key as it proved it (host.prove); nil until
	// it has.
	NoisePub []byte `json:"-"`
	// KeyProvenAt is when the key was first proven, or last changed.
	KeyProvenAt *time.Time `json:"-"`
	// KeyChangedAt is when a proven key was replaced by another, which reset Level to view.
	KeyChangedAt *time.Time `json:"-"`
	// Level is what this machine's agents may do to the owner's other machines.
	Level string `json:"-"`
	// SessionID is the identity-provider session the machine signs in with, as its token last
	// named it ("" when unknown). Removing the machine ends that session (signin.go).
	SessionID string `json:"-"`

	// Live is whether a running server process holds the machine's socket, and LiveSince when
	// that connection was made. Proof is where the connection stands with host.prove (a
	// ProofState value) and AnnouncedKey the key it announced. List and Directory fill these.
	Live         bool       `json:"-"`
	LiveSince    *time.Time `json:"-"`
	Proof        string     `json:"-"`
	AnnouncedKey string     `json:"-"`
}

// Machine levels (devices.level). There are two. LevelTerminal is from when there were three:
// steer now carries what it did, so people are shown a "terminal" as steer (currentLevel). It
// is still stored when an older app asks for it and still sent to machines as it is stored,
// because an agent from before the change gives a machine at steer less than one at terminal.
const (
	LevelView     = "view"
	LevelSteer    = "steer"
	LevelTerminal = "terminal"
)

// currentLevel is a level as people are shown it: view when none is set, and steer for the
// retired terminal.
func currentLevel(level string) string {
	if level = sentLevel(level); level == LevelTerminal {
		return LevelSteer
	}
	return level
}

// sentLevel is a level as machines are told it: the one stored, and view when none is set.
func sentLevel(level string) string {
	if level == "" {
		return LevelView
	}
	return level
}

// KeyOutcome is what proving a key did to the device's record.
type KeyOutcome int

const (
	// KeySame: the key was already the proven one.
	KeySame KeyOutcome = iota
	// KeyFirst: the device had no proven key; this one is now it.
	KeyFirst
	// KeyChanged: the device had another key. It is replaced and the level is back to view.
	KeyChanged
)

// ErrOtherOwner: the device id is enrolled to a different account.
var ErrOtherOwner = errors.New("this device is enrolled to another account")

// maxDevices is how many machines one account may have enrolled, and maxWakes how many wakes
// one machine may have waiting (an agent may have 32, on the machine's own count). Both are far
// more than anyone uses: they bound what one account, or one host token, can make the store keep.
const (
	maxDevices = 64
	maxWakes   = 1024
)

// ErrTooManyDevices: the account already has maxDevices machines.
var ErrTooManyDevices = errors.New("this account has as many machines as it may")

// errTooManyWakes: the machine already has maxWakes wakes waiting.
var errTooManyWakes = errors.New("this machine has as many wakes waiting as it may")

// DeviceStore keeps enrolments.
type DeviceStore interface {
	accountStore
	wakeStore
	pushStore
	relayStore
	signInStore
	// Enrol records the device for owner (again is fine; another owner is ErrOtherOwner; one
	// more than maxDevices is ErrTooManyDevices). A new name for a machine already enrolled
	// bumps the owner's directory revision.
	Enrol(ctx context.Context, d Device) error
	// Get returns the device, or nil when it is not enrolled.
	Get(ctx context.Context, id string) (*Device, error)
	List(ctx context.Context, owner string) ([]Device, error)
	CountDevices(ctx context.Context) (int64, error)
	// Rename sets owner's device's display name ("" goes back to its own); it reports whether
	// there was one.
	Rename(ctx context.Context, owner, id, name string) (bool, error)
	// Remove deletes owner's device; it reports whether there was one. It is a hard delete and
	// bumps the owner's directory revision in the same transaction.
	Remove(ctx context.Context, owner, id string) (bool, error)
	// ProveKey records the key owner's device id proved. A first key is stored; a different one
	// replaces it, resets the level to view and marks the change. Either bumps the owner's
	// directory revision in the same transaction. A device that is not enrolled to owner is
	// ErrNotEnrolled.
	ProveKey(ctx context.Context, owner, id string, pub []byte) (KeyOutcome, error)
	// Directory is the owner's directory revision and every device of theirs, read together.
	Directory(ctx context.Context, owner string) (int64, []Device, error)
	// SetLevel sets owner's device's level, clears a key change it showed, and bumps the
	// owner's directory revision in the same transaction. It reports whether there was one.
	SetLevel(ctx context.Context, owner, id, level string) (bool, error)
}

// ErrNotEnrolled: the device is not (or no longer) enrolled to the account.
var ErrNotEnrolled = errors.New("this device is not enrolled to this account")

// MemoryStore keeps enrolments, wakes, preferences and shapes in memory (development and tests).
type MemoryStore struct {
	mu      sync.Mutex
	devices map[string]Device
	// revisions is each owner's directory revision.
	revisions map[string]int64
	wakes     map[string]map[string]time.Time
	prefs     map[string]json.RawMessage
	shapes    map[string]map[string]ReportedShape
	sighted   map[string]map[string]map[string]bool // owner, shape id, host line (see ReportedShape.Sighting)
	revoked   map[[32]byte]time.Time
	github    memoryGitHub
	push      []pushRegistration
	agents    memAgentVersions
	grp       memoryGroups

	// Sealer seals group names (groups_store.go). Without one the store keeps no groups.
	Sealer *Sealer

	// What several Servers sharing this store coordinate through (relay_store.go).
	pods    map[string]memPod
	claims  map[string]memClaim
	gens    map[string]int64
	tickets map[string]memTicket
	present map[string]map[string]time.Time // pod, owner, until
	leases  map[string]map[string]memLease  // owner, client
	kept    map[KeptAlert]time.Time         // seen alerts not yet answered, and when they were seen
	ended   map[endedKey]memEnded           // sessions of removed machines (signin_store.go)
	subs    []chan Event
}

func (m *MemoryStore) Enrol(_ context.Context, d Device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(d.Owner) {
		return errAccountDeleted
	}
	if m.devices == nil {
		m.devices = map[string]Device{}
	}
	if old, ok := m.devices[d.ID]; ok {
		if old.Owner != d.Owner {
			return ErrOtherOwner
		}
		d.EnrolledAt, d.DisplayName = old.EnrolledAt, old.DisplayName
		d.NoisePub, d.KeyProvenAt, d.KeyChangedAt, d.Level = old.NoisePub, old.KeyProvenAt, old.KeyChangedAt, old.Level
		// As in PostgresStore.Enrol: only a connection that proved its key replaces the session.
		d.SessionID = old.SessionID
		if old.Name != d.Name {
			m.bump(d.Owner)
		}
	} else {
		n := 0
		for _, other := range m.devices {
			if other.Owner == d.Owner {
				n++
			}
		}
		if n >= maxDevices {
			return ErrTooManyDevices
		}
		d.EnrolledAt = time.Now().UTC()
	}
	if d.Level == "" {
		d.Level = LevelView
	}
	m.devices[d.ID] = d
	return nil
}

func (m *MemoryStore) Get(_ context.Context, id string) (*Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok {
		d = m.withConn(d)
		return &d, nil
	}
	return nil, nil
}

func (m *MemoryStore) List(_ context.Context, owner string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.Owner == owner {
			out = append(out, m.withConn(d))
		}
	}
	return out, nil
}

func (m *MemoryStore) Rename(_ context.Context, owner, id, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return false, nil
	}
	d.DisplayName = name
	m.devices[id] = d
	m.bump(owner)
	return true, nil
}

// withConn fills in what is known of the device's connection; m.mu is held.
func (m *MemoryStore) withConn(d Device) Device {
	c, ok := m.claims[d.ID]
	if !ok || !m.live(c) {
		return d
	}
	since := c.since
	d.Live, d.LiveSince, d.Proof, d.AnnouncedKey = true, &since, c.proof, c.announced
	return d
}

// bump raises owner's directory revision and tells every process; m.mu is held.
func (m *MemoryStore) bump(owner string) {
	if m.revisions == nil {
		m.revisions = map[string]int64{}
	}
	m.revisions[owner]++
	m.publish(Event{Kind: EventDirectory, Owner: owner})
}

// prove applies a proven key to d as ProveKey does; m.mu is held.
func (m *MemoryStore) prove(d *Device, pub []byte) KeyOutcome {
	now := time.Now().UTC()
	out := KeyFirst
	switch {
	case bytes.Equal(d.NoisePub, pub):
		return KeySame
	case d.NoisePub != nil:
		out = KeyChanged
		d.KeyChangedAt, d.Level = &now, LevelView
	}
	d.NoisePub, d.KeyProvenAt = bytes.Clone(pub), &now
	m.bump(d.Owner)
	return out
}

func (m *MemoryStore) ProveKey(_ context.Context, owner, id string, pub []byte) (KeyOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return KeySame, ErrNotEnrolled
	}
	out := m.prove(&d, pub)
	m.devices[id] = d
	return out, nil
}

func (m *MemoryStore) Directory(_ context.Context, owner string) (int64, []Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.Owner == owner {
			out = append(out, m.withConn(d))
		}
	}
	return m.revisions[owner], out, nil
}

func (m *MemoryStore) Remove(_ context.Context, owner, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; !ok || d.Owner != owner {
		return false, nil
	}
	m.removeDevice(owner, id)
	m.bump(owner)
	return true, nil
}

// removeDevice is called with m.mu held.
func (m *MemoryStore) removeDevice(owner, id string) {
	delete(m.devices, id)
	delete(m.wakes, id)
	delete(m.agents.pins, id)
	delete(m.claims, id)
	m.forgetGroups(owner, id)
	m.publish(Event{Kind: EventGone, ID: id, Owner: owner})
}

func (m *MemoryStore) CountDevices(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.devices)), nil
}
