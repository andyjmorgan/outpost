package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"
)

// What several server processes share so that any of them can serve any request: which process
// holds each machine's socket, tickets, which accounts have an app open or in use, and word of
// changes.
// PostgresStore keeps it in the database; MemoryStore keeps it in memory, where two Servers
// given the same MemoryStore behave as two processes do (development and tests).

// Pod is one running server process, as the others find it.
type Pod struct {
	// ID is new on every start.
	ID string
	// MeshAddr is where the other processes reach its mesh ("" when it has none), and MeshToken
	// what they must present there.
	MeshAddr, MeshToken string
}

// Route is where a connected machine's socket is.
type Route struct {
	Owner string
	Pod   Pod
	// Gen is the connection's generation: each connection of a device gets a higher one.
	Gen int64
}

// Claim is who holds a device's socket, as stored.
type Claim struct {
	Pod string
	Gen int64
}

// Event is word that something another process may hold has changed. Events are hints: one
// can be lost, so every process also checks what it holds on a timer (Server.recheck).
type Event struct {
	// Kind is EventClaim (a newer connection of device ID, at Gen), EventGone (device ID was
	// removed), EventAccountGone (Owner was deleted), EventDirectory (Owner's directory changed),
	// EventSeen (an app showed Owner an alert from device ID), EventGroups (Owner's groups
	// changed) or EventResync (events may have
	// been missed: check everything).
	Kind  string `json:"k"`
	ID    string `json:"id,omitempty"`
	Owner string `json:"o,omitempty"`
	Gen   int64  `json:"g,omitempty"`
	// Session and Request name the alert of an EventSeen.
	Session string `json:"s,omitempty"`
	Request string `json:"r,omitempty"`
}

const (
	EventAccountGone = "account-gone"
	EventClaim       = "claim"
	EventGone        = "gone"
	EventDirectory   = "dir"
	EventGroups      = "groups"
	EventResync      = "resync"
	EventSeen        = "seen"
)

// Proof states of a device's current connection (devices.conn_proof).
const (
	ProofStatePending     = "pending"
	ProofStateOK          = "ok"
	ProofStateUnsupported = "unsupported"
	ProofStateFailed      = "failed"
)

// ConnNote is what a connection has told the server about itself since it was claimed; nil
// fields are left as they are.
type ConnNote struct {
	Hello *safeHello
	// Key is the Noise key the machine announced (hex).
	Key *string
	// Proof is one of the ProofState values, or "".
	Proof string
}

var (
	// ErrSuperseded: a newer connection of the device has been claimed since this one.
	ErrSuperseded = errors.New("a newer connection of this device has taken over")
	// ErrKeyHeld: the device's live connection proved another key.
	ErrKeyHeld = errors.New("this device's proven connection is still live")
)

// podStale is how long after its last heartbeat a process still counts as running. Every
// connection it claimed stops counting as live with it.
var (
	podHeartbeat = 5 * time.Second
	podStale     = 20 * time.Second
)

type relayStore interface {
	// Heartbeat records that pod is running, now.
	Heartbeat(ctx context.Context, pod Pod) error
	RemovePod(ctx context.Context, id string) error
	LivePods(ctx context.Context) ([]Pod, error)

	// Connect is the first step of a machine's connection arriving at pod. A device that has a
	// proven key and a live connection is only taken over by a connection that proves the same
	// key: mustProve is true and nothing is claimed yet (ProveConn with gen 0 does it).
	// Otherwise the connection is claimed at once, under the generation returned. A device not
	// enrolled to owner is ErrNotEnrolled.
	Connect(ctx context.Context, owner, id, pod string) (gen int64, mustProve bool, err error)
	// ProveConn records the key a connection proved, as ProveKey does. With gen 0 the
	// connection was waiting (Connect's mustProve): it is claimed in the same step, unless the
	// device's live connection holds another key (ErrKeyHeld). With the generation Connect
	// returned, the connection must still be the device's newest (ErrSuperseded). It returns
	// the connection's generation.
	ProveConn(ctx context.Context, owner, id, pod string, gen int64, pub []byte) (KeyOutcome, int64, error)
	// NoteConn records what the device's connection (pod, gen) said about itself; it does
	// nothing once that connection is no longer the newest.
	NoteConn(ctx context.Context, id, pod string, gen int64, note ConnNote) error
	// Release gives up the claim (pod, gen) on a device whose socket ended.
	Release(ctx context.Context, id, pod string, gen int64) error
	// Route is where the device's live connection is; nil when it has none.
	Route(ctx context.Context, id string) (*Route, error)
	// Claims is who holds each of the devices now; a device that is not enrolled is left out.
	Claims(ctx context.Context, ids []string) (map[string]Claim, error)
	// Revisions is each owner's directory revision.
	Revisions(ctx context.Context, owners []string) (map[string]int64, error)

	// NewTicket stores a single-use ticket by its hash; SpendTicket redeems it once.
	NewTicket(ctx context.Context, hash []byte, owner, clientType string, ttl time.Duration) error
	SpendTicket(ctx context.Context, hash []byte) (owner, clientType string, ok bool, err error)

	// SetPresence replaces the accounts pod says have an app open; each lasts ttl unless it is
	// set again. Present reports whether any process says owner has one.
	SetPresence(ctx context.Context, pod string, owners []string, ttl time.Duration) error
	Present(ctx context.Context, owner string) (bool, error)

	// SetLease records what one of owner's clients says of the person at it, for ttl from now
	// by the store's clock; DropLease forgets it. LeaseHeld reports whether any of owner's
	// clients holds an unexpired lease in state (presence.go), and what every client that
	// does has in common.
	SetLease(ctx context.Context, l Lease, ttl time.Duration) error
	DropLease(ctx context.Context, owner, client string) error
	LeaseHeld(ctx context.Context, owner, state string) (Leased, error)

	// KeepAlert remembers a request the person was shown and has not answered (alerts.go);
	// ClearAlert forgets it, and reports whether it was kept. DueAlerts takes out and returns
	// the kept alerts that should now go to the phone: those whose owner has no client in
	// use any more, and those seen longer ago than after. Each is returned once, whichever
	// process asks.
	KeepAlert(ctx context.Context, a KeptAlert) error
	ClearAlert(ctx context.Context, a KeptAlert) (bool, error)
	DueAlerts(ctx context.Context, after time.Duration) ([]DueAlert, error)

	// UpdatePreferences reads owner's preferences, has change make the new document, and
	// stores it, as one step no other change to them can come between.
	UpdatePreferences(ctx context.Context, owner string, refreshDirectory bool, change func(old json.RawMessage) (json.RawMessage, error)) error

	// Subscribe calls fn with each event until ctx ends. Tell sends one to every process.
	Subscribe(ctx context.Context, fn func(Event))
	Tell(ctx context.Context, e Event) error
}

// ---- MemoryStore ----

type memClaim struct {
	pod       string
	gen       int64
	since     time.Time
	proof     string
	announced string
}

type memTicket struct {
	owner, clientType string
	expires           time.Time
}

type memPod struct {
	Pod
	seen time.Time
}

// publish sends an event to every subscriber; m.mu is held. A subscriber that is not keeping
// up misses it, as a dropped notification would be.
func (m *MemoryStore) publish(e Event) {
	for _, ch := range m.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (m *MemoryStore) Tell(_ context.Context, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publish(e)
	return nil
}

func (m *MemoryStore) Subscribe(ctx context.Context, fn func(Event)) {
	ch := make(chan Event, 4096)
	m.mu.Lock()
	m.subs = append(m.subs, ch)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		for i, c := range m.subs {
			if c == ch {
				m.subs = append(m.subs[:i], m.subs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-ch:
			fn(e)
		}
	}
}

func (m *MemoryStore) Heartbeat(_ context.Context, pod Pod) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pods == nil {
		m.pods = map[string]memPod{}
	}
	now := time.Now()
	m.pods[pod.ID] = memPod{pod, now}
	maps.DeleteFunc(m.revoked, func(_ [32]byte, expires time.Time) bool { return !expires.After(now) })
	return nil
}

func (m *MemoryStore) RemovePod(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pods, id)
	delete(m.present, id)
	return nil
}

func (m *MemoryStore) LivePods(context.Context) ([]Pod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Pod
	for _, p := range m.pods {
		if time.Since(p.seen) < podStale {
			out = append(out, p.Pod)
		}
	}
	return out, nil
}

// live reports whether the claim's process is running; m.mu is held.
func (m *MemoryStore) live(c memClaim) bool {
	p, ok := m.pods[c.pod]
	return c.pod != "" && ok && time.Since(p.seen) < podStale
}

// take claims id for pod under the next generation; m.mu is held.
func (m *MemoryStore) take(id, pod, proof string) int64 {
	if m.claims == nil {
		m.claims = map[string]memClaim{}
	}
	if m.gens == nil {
		m.gens = map[string]int64{}
	}
	m.gens[id]++
	gen := m.gens[id]
	m.claims[id] = memClaim{pod: pod, gen: gen, since: time.Now().UTC(), proof: proof}
	m.publish(Event{Kind: EventClaim, ID: id, Gen: gen})
	return gen
}

func (m *MemoryStore) Connect(_ context.Context, owner, id, pod string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return 0, false, ErrNotEnrolled
	}
	if d.NoisePub != nil && m.live(m.claims[id]) {
		return 0, true, nil
	}
	return m.take(id, pod, ProofStatePending), false, nil
}

func (m *MemoryStore) ProveConn(_ context.Context, owner, id, pod string, gen int64, pub []byte) (KeyOutcome, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return KeySame, 0, ErrNotEnrolled
	}
	cur := m.claims[id]
	switch {
	case gen != 0 && (cur.gen != gen || cur.pod != pod):
		return KeySame, 0, ErrSuperseded
	case gen == 0 && d.NoisePub != nil && m.live(cur) && !bytes.Equal(d.NoisePub, pub):
		return KeySame, 0, ErrKeyHeld
	}
	out := m.prove(&d, pub)
	m.devices[id] = d
	if gen == 0 {
		gen = m.take(id, pod, ProofStateOK)
	} else {
		cur.proof = ProofStateOK
		m.claims[id] = cur
	}
	return out, gen, nil
}

func (m *MemoryStore) NoteConn(_ context.Context, id, pod string, gen int64, note ConnNote) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.claims[id]
	d, enrolled := m.devices[id]
	if !ok || !enrolled || c.pod != pod || c.gen != gen {
		return nil
	}
	if note.Hello != nil {
		d.OS, d.Arch, d.AgentVersion = note.Hello.OS, note.Hello.Arch, note.Hello.AgentVersion
		m.devices[id] = d
	}
	if note.Key != nil {
		c.announced = *note.Key
	}
	if note.Proof != "" {
		c.proof = note.Proof
	}
	m.claims[id] = c
	return nil
}

func (m *MemoryStore) Release(_ context.Context, id, pod string, gen int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.claims[id]; ok && c.pod == pod && c.gen == gen {
		delete(m.claims, id)
	}
	return nil
}

func (m *MemoryStore) Route(_ context.Context, id string) (*Route, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	c := m.claims[id]
	if !ok || !m.live(c) {
		return nil, nil
	}
	return &Route{Owner: d.Owner, Pod: m.pods[c.pod].Pod, Gen: c.gen}, nil
}

func (m *MemoryStore) Claims(_ context.Context, ids []string) (map[string]Claim, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]Claim{}
	for _, id := range ids {
		if _, ok := m.devices[id]; ok {
			c := m.claims[id]
			out[id] = Claim{Pod: c.pod, Gen: c.gen}
		}
	}
	return out, nil
}

func (m *MemoryStore) Revisions(_ context.Context, owners []string) (map[string]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int64{}
	for _, o := range owners {
		out[o] = m.revisions[o]
	}
	return out, nil
}

func (m *MemoryStore) NewTicket(_ context.Context, hash []byte, owner, clientType string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(owner) {
		return errAccountDeleted
	}
	if m.tickets == nil {
		m.tickets = map[string]memTicket{}
	}
	now := time.Now()
	for k, v := range m.tickets {
		if now.After(v.expires) {
			delete(m.tickets, k)
		}
	}
	m.tickets[string(hash)] = memTicket{owner, clientType, now.Add(ttl)}
	return nil
}

func (m *MemoryStore) SpendTicket(_ context.Context, hash []byte) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tickets[string(hash)]
	delete(m.tickets, string(hash))
	if !ok || time.Now().After(t.expires) {
		return "", "", false, nil
	}
	return t.owner, t.clientType, true, nil
}

func (m *MemoryStore) SetPresence(_ context.Context, pod string, owners []string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.present == nil {
		m.present = map[string]map[string]time.Time{}
	}
	set := map[string]time.Time{}
	for _, o := range owners {
		if !m.accountDeleted(o) {
			set[o] = time.Now().Add(ttl)
		}
	}
	m.present[pod] = set
	return nil
}

func (m *MemoryStore) Present(_ context.Context, owner string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for pod, set := range m.present {
		// Only a process that is still running is believed: one that crashed left its word behind.
		if p, ok := m.pods[pod]; !ok || time.Since(p.seen) >= podStale {
			continue
		}
		if until, ok := set[owner]; ok && time.Now().Before(until) {
			return true, nil
		}
	}
	return false, nil
}

type memLease struct {
	kind, state   string
	seen, notices bool
	expires       time.Time
}

func (m *MemoryStore) SetLease(_ context.Context, l Lease, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(l.Owner) {
		return errAccountDeleted
	}
	if m.leases == nil {
		m.leases = map[string]map[string]memLease{}
	}
	now := time.Now()
	for owner, held := range m.leases {
		maps.DeleteFunc(held, func(_ string, l memLease) bool { return !l.expires.After(now) })
		if len(held) == 0 {
			delete(m.leases, owner)
		}
	}
	if m.leases[l.Owner] == nil {
		m.leases[l.Owner] = map[string]memLease{}
	}
	m.leases[l.Owner][l.Client] = memLease{l.Kind, l.State, l.Seen, l.Notices, now.Add(ttl)}
	return nil
}

func (m *MemoryStore) DropLease(_ context.Context, owner, client string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.leases[owner], client)
	return nil
}

func (m *MemoryStore) LeaseHeld(_ context.Context, owner, state string) (Leased, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := Leased{Seen: true, Notices: true}
	for _, l := range m.leases[owner] {
		if l.state == state && l.expires.After(now) {
			out.Held = true
			out.Seen, out.Notices = out.Seen && l.seen, out.Notices && l.notices
		}
	}
	if !out.Held {
		return Leased{}, nil
	}
	return out, nil
}

func (m *MemoryStore) KeepAlert(_ context.Context, a KeptAlert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(a.Owner) {
		return errAccountDeleted
	}
	if m.kept == nil {
		m.kept = map[KeptAlert]time.Time{}
	}
	for k := range m.kept {
		if k.sameRequest(a) {
			return nil
		}
	}
	m.kept[a] = time.Now()
	return nil
}

func (m *MemoryStore) ClearAlert(_ context.Context, a KeptAlert) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for k := range m.kept {
		if k.sameRequest(a) {
			delete(m.kept, k)
			found = true
		}
	}
	return found, nil
}

func (m *MemoryStore) DueAlerts(_ context.Context, after time.Duration) ([]DueAlert, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	inUse := func(owner string) bool {
		for _, l := range m.leases[owner] {
			if l.state == PresenceActive && l.expires.After(now) {
				return true
			}
		}
		return false
	}
	var due []DueAlert
	for k, seen := range m.kept {
		late := now.Sub(seen) >= after
		if late || !inUse(k.Owner) {
			due = append(due, DueAlert{KeptAlert: k, Late: late})
			delete(m.kept, k)
		}
	}
	return due, nil
}

func (m *MemoryStore) UpdatePreferences(_ context.Context, owner string, refreshDirectory bool, change func(json.RawMessage) (json.RawMessage, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(owner) {
		return errAccountDeleted
	}
	doc, err := change(m.prefs[owner])
	if err != nil {
		return err
	}
	if m.prefs == nil {
		m.prefs = map[string]json.RawMessage{}
	}
	m.prefs[owner] = doc
	if refreshDirectory {
		m.bump(owner)
	}
	return nil
}
