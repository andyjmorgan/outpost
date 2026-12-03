package server

import (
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
}

// ErrOtherOwner: the device id is enrolled to a different account.
var ErrOtherOwner = errors.New("this device is enrolled to another account")

// DeviceStore keeps enrolments.
type DeviceStore interface {
	wakeStore
	// Enrol records the device for owner (again is fine; another owner is ErrOtherOwner).
	Enrol(ctx context.Context, d Device) error
	// Get returns the device, or nil when it is not enrolled.
	Get(ctx context.Context, id string) (*Device, error)
	List(ctx context.Context, owner string) ([]Device, error)
	CountDevices(ctx context.Context) (int64, error)
	// Rename sets owner's device's display name ("" goes back to its own); it reports whether
	// there was one.
	Rename(ctx context.Context, owner, id, name string) (bool, error)
	// Remove deletes owner's device; it reports whether there was one.
	Remove(ctx context.Context, owner, id string) (bool, error)
}

// MemoryStore keeps enrolments, wakes, preferences and shapes in memory (development and tests).
type MemoryStore struct {
	mu      sync.Mutex
	devices map[string]Device
	wakes   map[string]map[string]time.Time
	prefs   map[string]json.RawMessage
	shapes  map[string]map[string]ReportedShape
	sighted map[string]map[string]map[string]bool // owner, shape id, host line (see ReportedShape.Sighting)
	github  memoryGitHub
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
	} else {
		d.EnrolledAt = time.Now().UTC()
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
	return true, nil
}

func (m *MemoryStore) Remove(_ context.Context, owner, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; !ok || d.Owner != owner {
		return false, nil
	}
	delete(m.devices, id)
	delete(m.wakes, id)
	return true, nil
}

func (m *MemoryStore) CountDevices(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.devices)), nil
}
