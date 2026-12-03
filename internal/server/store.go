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
}

// Machine levels (devices.level).
const (
	LevelView     = "view"
	LevelSteer    = "steer"
	LevelTerminal = "terminal"
)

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

// DeviceStore keeps enrolments.
type DeviceStore interface {
	wakeStore
	pushStore
	// Enrol records the device for owner (again is fine; another owner is ErrOtherOwner). A new
	// name for a machine already enrolled bumps the owner's directory revision.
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
	github    memoryGitHub
	access    map[string][]AccessEvent
	push      []pushRegistration
}

func (m *MemoryStore) Enrol(_ context.Context, d Device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.devices == nil {
		m.devices = map[string]Device{}
	}
	if old, ok := m.devices[d.ID]; ok {
		if old.Owner != d.Owner {
			return ErrOtherOwner
		}
		d.EnrolledAt, d.DisplayName = old.EnrolledAt, old.DisplayName
		d.NoisePub, d.KeyProvenAt, d.KeyChangedAt, d.Level = old.NoisePub, old.KeyProvenAt, old.KeyChangedAt, old.Level
		if old.Name != d.Name {
			m.bump(d.Owner)
		}
	} else {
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
			out = append(out, d)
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

// bump raises owner's directory revision; m.mu is held.
func (m *MemoryStore) bump(owner string) {
	if m.revisions == nil {
		m.revisions = map[string]int64{}
	}
	m.revisions[owner]++
}

func (m *MemoryStore) ProveKey(_ context.Context, owner, id string, pub []byte) (KeyOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return KeySame, ErrNotEnrolled
	}
	now := time.Now().UTC()
	out := KeyFirst
	switch {
	case bytes.Equal(d.NoisePub, pub):
		return KeySame, nil
	case d.NoisePub != nil:
		out = KeyChanged
		d.KeyChangedAt, d.Level = &now, LevelView
	}
	d.NoisePub, d.KeyProvenAt = bytes.Clone(pub), &now
	m.devices[id] = d
	m.bump(owner)
	return out, nil
}

func (m *MemoryStore) Directory(_ context.Context, owner string) (int64, []Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.Owner == owner {
			out = append(out, d)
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
	delete(m.devices, id)
	delete(m.wakes, id)
	m.bump(owner)
	return true, nil
}

func (m *MemoryStore) CountDevices(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.devices)), nil
}
