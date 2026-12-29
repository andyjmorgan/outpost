package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// How a fake machine answers host.prove.
const (
	answerGood        = "good"
	answerUnsupported = "unsupported" // an agent from before host.prove
	answerSilent      = "silent"
	answerWrongOwner  = "wrong-owner"
	answerWrongDevice = "wrong-device"
	answerZero        = "zero" // a low-order key, whose DH result is all zero
	answerSlow        = "slow" // a good answer, 300 ms late
)

// fakeHost is a machine's socket that answers host.prove and collects directory snapshots.
type fakeHost struct {
	ws        *websocket.Conn
	snapshots chan wire.DirectorySnapshotParams
	closed    chan error
}

func dialHost(t *testing.T, url, token, device string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/api/v1/hosts/connect",
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Device-Id": {device}, "Authorization": {"Bearer " + token}}})
}

// startHost connects a fake machine of owner's with key, answering host.prove as told.
func startHost(t *testing.T, url, owner, device string, key noise.DHKey, answer string) *fakeHost {
	t.Helper()
	return startHostWith(t, url, "host:"+owner, owner, device, key, answer)
}

// startHostWith connects as startHost does, with a token of its own.
func startHostWith(t *testing.T, url, token, owner, device string, key noise.DHKey, answer string) *fakeHost {
	t.Helper()
	ws, _, err := dialHost(t, url, token, device)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	f := &fakeHost{ws: ws, snapshots: make(chan wire.DirectorySnapshotParams, 16), closed: make(chan error, 1)}
	hello, _ := wire.NewNotification(wire.MethodHostKey, wire.HostKeyParams{PublicKey: hex.EncodeToString(key.Public)})
	f.send(hello)
	go func() {
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				f.closed <- err
				return
			}
			var msg wire.Message
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Method {
			case wire.MethodDirectorySnapshot:
				var p wire.DirectorySnapshotParams
				json.Unmarshal(msg.Params, &p)
				f.snapshots <- p
			case wire.MethodHostProve:
				go f.prove(&msg, owner, device, key, answer)
			}
		}
	}()
	return f
}

func (f *fakeHost) send(msg *wire.Message) {
	data, _ := json.Marshal(msg)
	_ = f.ws.Write(context.Background(), websocket.MessageText, data)
}

func (f *fakeHost) prove(msg *wire.Message, owner, device string, key noise.DHKey, answer string) {
	var p wire.HostProveParams
	json.Unmarshal(msg.Params, &p)
	nonce, _ := hex.DecodeString(p.Nonce)
	eph, _ := hex.DecodeString(p.Ephemeral)
	pub := key.Public
	switch answer {
	case answerSilent:
		return
	case answerSlow:
		time.Sleep(300 * time.Millisecond)
	case answerUnsupported:
		f.send(wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "method not found: host.prove")))
		return
	case answerWrongOwner:
		owner = "mallory"
	case answerWrongDevice:
		device = "elsewhere"
	case answerZero:
		pub = make([]byte, 32)
	}
	mac, err := sc.ProveMAC(key.Private, key.Public, eph, nonce, device, owner)
	if err != nil {
		mac = make([]byte, 32)
	}
	res, _ := wire.NewResult(msg.ID, wire.HostProveResult{PublicKey: hex.EncodeToString(pub), MAC: hex.EncodeToString(mac)})
	f.send(res)
}

func (f *fakeHost) snapshot(t *testing.T) wire.DirectorySnapshotParams {
	t.Helper()
	select {
	case p := <-f.snapshots:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no directory snapshot")
	}
	return wire.DirectorySnapshotParams{}
}

func (f *fakeHost) noSnapshot(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case p := <-f.snapshots:
		t.Fatalf("an unexpected snapshot: %+v", p)
	case <-time.After(wait):
	}
}

func (f *fakeHost) closeCode(t *testing.T) websocket.StatusCode {
	t.Helper()
	select {
	case err := <-f.closed:
		return websocket.CloseStatus(err)
	case <-time.After(5 * time.Second):
		t.Fatal("the socket stayed open")
	}
	return -1
}

func newKey(t *testing.T) noise.DHKey {
	k, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type dirRig struct {
	t     *testing.T
	s     *Server
	store *MemoryStore
	h     *harness
}

func newDirRig(t *testing.T, store *MemoryStore) *dirRig {
	if store == nil {
		store = &MemoryStore{}
	}
	s := &Server{Auth: tokenAuth{}, Devices: store, LocalMCP: true, ProveTimeout: 500 * time.Millisecond}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &dirRig{t, s, store, &harness{t, srv}}
}

func (r *dirRig) enrol(owner string, ids ...string) {
	for _, id := range ids {
		if code, _ := r.h.do("POST", "/api/v1/devices/enrol", "host:"+owner, `{"deviceId":"`+id+`","name":"`+id+`"}`); code != 200 {
			r.t.Fatalf("enrol %s: %d", id, code)
		}
	}
}

type listedHost struct {
	HostID  string `json:"hostId"`
	Online  bool   `json:"online"`
	HostKey string `json:"hostKey"`
	Level   string `json:"level"`
	Access  string `json:"access"`
}

func (r *dirRig) list(owner string) map[string]listedHost {
	r.t.Helper()
	code, body := r.h.do("GET", "/api/v1/hosts", "web:"+owner, "")
	if code != 200 {
		r.t.Fatalf("list: %d", code)
	}
	var out struct{ Hosts []listedHost }
	json.Unmarshal([]byte(body), &out)
	m := map[string]listedHost{}
	for _, h := range out.Hosts {
		m[h.HostID] = h
	}
	return m
}

// eventually waits for the listing to say what want says.
func (r *dirRig) eventually(owner string, want func(map[string]listedHost) bool) map[string]listedHost {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		l := r.list(owner)
		if want(l) {
			return l
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the listing never got there: %+v", l)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *dirRig) device(id string) Device {
	d, _ := r.store.Get(context.Background(), id)
	if d == nil {
		r.t.Fatalf("no device %s", id)
	}
	return *d
}

func (r *dirRig) conn(id string) *hostConn {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.hosts[id]
}

func TestSnapshotCarriesMCPUsage(t *testing.T) {
	s := &Server{LocalMCP: true}
	snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, false)
	if snap.MCPUsage == nil || !*snap.MCPUsage || snap.WarmCompaction == nil || !*snap.WarmCompaction {
		t.Fatalf("snapshot: mcp=%v warm=%v", snap.MCPUsage, snap.WarmCompaction)
	}
}

// Named schedules are on for everyone: agents from before read the snapshot's field, so it is
// always true, and the Labs option and anyone's earlier choice are gone.
func TestNamedSchedulesAreOnForEveryone(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{LocalMCP: true, Auth: tokenAuth{}, Devices: store, Features: Features{FeatureMultipleAgentSchedules: false}}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, false); snap.MultipleAgentSchedules == nil || !*snap.MultipleAgentSchedules {
		t.Fatalf("snapshot: %v", snap.MultipleAgentSchedules)
	}
	if err := store.SetPreferences(t.Context(), "alice", json.RawMessage(`{"features":{"multiple_agent_schedules":false}}`)); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, body := h.do("GET", "/api/v1/features", "web:alice", ""); code != 200 || !strings.Contains(body, `"multiple_agent_schedules":true`) {
		t.Fatalf("features for someone who had chosen off: %d %s", code, body)
	}
	if code, body := h.do("GET", "/api/v1/features/options", "web:alice", ""); code != 200 || strings.Contains(body, "multiple_agent_schedules") {
		t.Fatalf("still offered in Labs: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/v1/features/options/multiple_agent_schedules", "web:alice", `{"on":false}`); code != 404 {
		t.Fatalf("choice still taken: %d", code)
	}
}

// The Inbox switch reaches machines, which offer named agents the question tools by it.
func TestSnapshotCarriesInbox(t *testing.T) {
	s := &Server{LocalMCP: true}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, false); snap.Inbox == nil || *snap.Inbox {
		t.Fatalf("inbox off: %v", snap.Inbox)
	}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, true, false, false); snap.Inbox == nil || !*snap.Inbox {
		t.Fatalf("inbox on: %v", snap.Inbox)
	}
	if !inDirectory(FeatureInbox) {
		t.Fatal("changing the Inbox switch must push the directory again")
	}
}

func TestAMachineProvesItsKeyAndIsSentItsDirectory(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	key := newKey(t)
	f := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	snap := f.snapshot(t)
	if snap.Owner != "alice" || snap.Revision < 1 || len(snap.Siblings) != 0 || !snap.LocalMCP || snap.SiblingAccess {
		t.Fatalf("first snapshot: %+v", snap)
	}
	if d := r.device("box1"); hex.EncodeToString(d.NoisePub) != hex.EncodeToString(key.Public) || d.KeyProvenAt == nil || d.Level != LevelView {
		t.Fatalf("stored: %+v", d)
	}
	// Sibling traffic needs a proof and a snapshot on this connection.
	if c := r.conn("box1"); c == nil || !ready(c) {
		t.Fatal("the proven machine is not ready for sibling traffic after its snapshot")
	}
	l := r.list("alice")["box1"]
	if l.Access != "applied" || l.Level != "view" || l.HostKey != hex.EncodeToString(key.Public) {
		t.Fatalf("listing: %+v", l)
	}
	// A browser still reaches it as before.
	if got := r.h.client(r.h.ticket("web:alice"), "box1"); got != "open" {
		t.Fatalf("browser: %s", got)
	}
}

func TestABadProofStoresNothingAndTheMachineKeepsWorking(t *testing.T) {
	for _, answer := range []string{answerWrongOwner, answerWrongDevice, answerZero, answerSilent} {
		t.Run(answer, func(t *testing.T) {
			r := newDirRig(t, nil)
			r.enrol("alice", "box1")
			f := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answer)
			r.eventually("alice", func(l map[string]listedHost) bool {
				c := r.conn("box1")
				return c != nil && c.proof.Load() == proofFailed
			})
			if d := r.device("box1"); d.NoisePub != nil {
				t.Fatalf("a bad proof stored a key: %+v", d)
			}
			if l := r.list("alice")["box1"]; l.Access != "waiting" || !l.Online {
				t.Fatalf("listing: %+v", l)
			}
			if c := r.conn("box1"); c.siblingReady() {
				t.Fatal("an unproven machine is ready for sibling traffic")
			}
			f.noSnapshot(t, 100*time.Millisecond)
			if got := r.h.client(r.h.ticket("web:alice"), "box1"); got != "open" {
				t.Fatalf("browser: %s", got)
			}
		})
	}
}

func TestAnOldAgentStillWorksAndAsksForAnUpdate(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	key := newKey(t)
	f := startHost(t, r.h.srv.URL, "alice", "box1", key, answerUnsupported)
	l := r.eventually("alice", func(l map[string]listedHost) bool { return l["box1"].Access == "update" })
	// Browsers get the key it announced, as before.
	if !l["box1"].Online || l["box1"].HostKey != hex.EncodeToString(key.Public) {
		t.Fatalf("listing: %+v", l["box1"])
	}
	if got := r.h.client(r.h.ticket("web:alice"), "box1"); got != "open" {
		t.Fatalf("browser: %s", got)
	}
	f.noSnapshot(t, 100*time.Millisecond)
	// One that never answers at all reads as waiting.
	r.enrol("alice", "box2")
	startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerSilent)
	if l := r.list("alice")["box2"]; l.Access != "waiting" || !l.Online {
		t.Fatalf("silent: %+v", l)
	}
}

func TestAProvenKeySurvivesAServerRestartWithoutARevisionChange(t *testing.T) {
	store := &MemoryStore{}
	r := newDirRig(t, store)
	r.enrol("alice", "box1")
	key := newKey(t)
	f := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	first := f.snapshot(t)
	f.ws.Close(websocket.StatusNormalClosure, "")

	again := newDirRig(t, store)
	g := startHost(t, again.h.srv.URL, "alice", "box1", key, answerGood)
	if snap := g.snapshot(t); snap.Revision != first.Revision {
		t.Fatalf("the same key moved the revision: %d then %d", first.Revision, snap.Revision)
	}
	if l := again.list("alice")["box1"]; l.Access != "applied" {
		t.Fatalf("after a restart: %+v", l)
	}
}

func TestAKeyChangeResetsTheLevelToView(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1", "box2")
	f := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	f.snapshot(t)
	f.ws.Close(websocket.StatusNormalClosure, "")
	r.eventually("alice", func(l map[string]listedHost) bool { return !l["box1"].Online })
	r.setLevel("box1", LevelSteer)

	watcher := startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerGood)
	before := watcher.snapshot(t)
	if before.Siblings[0].Level != wire.MachineLevelSteer {
		t.Fatalf("before: %+v", before)
	}
	// Reinstalled: a new key, with no proven connection live.
	reinstalled := newKey(t)
	g := startHost(t, r.h.srv.URL, "alice", "box1", reinstalled, answerGood)
	g.snapshot(t)
	after := watcher.snapshot(t)
	if after.Revision <= before.Revision || after.Siblings[0].Level != wire.MachineLevelView || after.Siblings[0].NoisePub != hex.EncodeToString(reinstalled.Public) {
		t.Fatalf("after the key change: %+v (before %+v)", after, before)
	}
	if l := r.list("alice")["box1"]; l.Access != "changed" || l.Level != "view" {
		t.Fatalf("listing: %+v", l)
	}
}

// setLevel stands in for the level API, which comes later.
func (r *dirRig) setLevel(id, level string) {
	r.store.mu.Lock()
	d := r.store.devices[id]
	d.Level = level
	r.store.devices[id] = d
	r.store.bump(d.Owner)
	r.store.mu.Unlock()
}

func TestAKeyChangeIsRefusedWhileTheProvenConnectionIsLive(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1", "box2")
	key := newKey(t)
	real := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	real.snapshot(t)
	original := r.conn("box1")

	// Another of alice's machines claims box1's id with its own key: refused, retryable, and
	// the real one stays connected and listed under its key.
	impostor := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	if code := impostor.closeCode(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("impostor closed with %d", code)
	}
	if r.conn("box1") != original {
		t.Fatal("the impostor replaced the proven connection")
	}
	if d := r.device("box1"); hex.EncodeToString(d.NoisePub) != hex.EncodeToString(key.Public) {
		t.Fatal("the impostor's key was stored")
	}
	// One that does not prove at all is refused the same way.
	old := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerUnsupported)
	if code := old.closeCode(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("an unproven connection closed with %d", code)
	}
	// The same machine reconnecting (a restart while the old socket lingers) proves the same
	// key and replaces it.
	restart := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	restart.snapshot(t)
	if code := real.closeCode(t); code != closeFenced {
		t.Fatalf("the lingering connection closed with %d", code)
	}
	if c := r.conn("box1"); c == original || c == nil || !ready(c) {
		t.Fatal("the restarted connection is not the registered one")
	}
}

func TestAMachineCatchesUpOnReconnect(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1", "box2", "box3")
	k1 := newKey(t)
	for _, id := range []string{"box2", "box3"} {
		f := startHost(t, r.h.srv.URL, "alice", id, newKey(t), answerGood)
		f.snapshot(t)
	}
	f := startHost(t, r.h.srv.URL, "alice", "box1", k1, answerGood)
	if snap := f.snapshot(t); len(snap.Siblings) != 2 {
		t.Fatalf("first: %+v", snap)
	}
	f.ws.Close(websocket.StatusNormalClosure, "")
	r.eventually("alice", func(l map[string]listedHost) bool { return !l["box1"].Online })
	// While box1 is away, box3 is removed and box2 is renamed.
	if code, _ := r.h.do("DELETE", "/api/v1/devices/box3", "web:alice", ""); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := r.h.do("PATCH", "/api/v1/devices/box2", "web:alice", `{"displayName":"studio"}`); code != 204 {
		t.Fatalf("rename: %d", code)
	}
	g := startHost(t, r.h.srv.URL, "alice", "box1", k1, answerGood)
	snap := g.snapshot(t)
	if len(snap.Siblings) != 1 || snap.Siblings[0].DeviceID != "box2" || snap.Siblings[0].Name != "studio" {
		t.Fatalf("after reconnecting: %+v", snap)
	}
}

func TestARemovalIsPushedAndNotResurrectedByAnOlderServer(t *testing.T) {
	store := &MemoryStore{}
	r := newDirRig(t, store)
	r.enrol("alice", "box1", "box2")
	a := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	a.snapshot(t)
	b := startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerGood)
	b.snapshot(t)
	withB := a.snapshot(t)
	if len(withB.Siblings) != 1 {
		t.Fatalf("box1 does not see box2: %+v", withB)
	}
	if code, _ := r.h.do("DELETE", "/api/v1/devices/box2", "web:alice", ""); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code := b.closeCode(t); code != closeRevoked {
		t.Fatalf("removed machine closed with %d", code)
	}
	gone := a.snapshot(t)
	if len(gone.Siblings) != 0 || gone.Revision <= withB.Revision {
		t.Fatalf("the removal was not pushed: %+v", gone)
	}
	// Rolling the server back to an older image keeps the same database: the removal was a hard
	// delete, so nothing brings the machine back.
	older := &Server{Auth: tokenAuth{}, Devices: store}
	srv := httptest.NewServer(older.Handler())
	t.Cleanup(srv.Close)
	if _, resp, err := dialHost(t, srv.URL, "host:alice", "box2"); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("the removed machine reconnecting after a rollback: %v", err)
	}
	if d, _ := store.Get(context.Background(), "box2"); d != nil {
		t.Fatalf("the removed machine is back: %+v", d)
	}
}

func TestTheDirectoryOnlyCarriesTheAccountsOwnMachines(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	r.enrol("bob", "bobbox")
	b := startHost(t, r.h.srv.URL, "bob", "bobbox", newKey(t), answerGood)
	b.snapshot(t)
	a := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	if snap := a.snapshot(t); len(snap.Siblings) != 0 || snap.Owner != "alice" {
		t.Fatalf("alice's snapshot: %+v", snap)
	}
	// Bob's machine hears nothing of alice's.
	b.noSnapshot(t, 100*time.Millisecond)
}

func TestTheRevisionIsStableWhenNothingChanges(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	key := newKey(t)
	var revs []int64
	for range 3 {
		f := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
		revs = append(revs, f.snapshot(t).Revision)
		f.ws.Close(websocket.StatusNormalClosure, "")
		r.eventually("alice", func(l map[string]listedHost) bool { return !l["box1"].Online })
	}
	if revs[0] != revs[1] || revs[1] != revs[2] {
		t.Fatalf("revisions moved without a change: %v", revs)
	}
}

// Two connections wait on the same proven one: the machine itself, restarting, gets in first;
// the impostor, answering later, must still be checked against the key now registered.
func TestAKeyChangeIsRefusedWhenTheLiveConnectionChangedWhileProving(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	key := newKey(t)
	real := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	real.snapshot(t)
	impostor := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerSlow)
	time.Sleep(50 * time.Millisecond)
	restart := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	restart.snapshot(t)
	if code := impostor.closeCode(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("impostor closed with %d", code)
	}
	if d := r.device("box1"); hex.EncodeToString(d.NoisePub) != hex.EncodeToString(key.Public) {
		t.Fatal("the impostor's key was stored")
	}
	if c := r.conn("box1"); c == nil || !ready(c) || hex.EncodeToString(*c.provenKey.Load()) != hex.EncodeToString(key.Public) {
		t.Fatal("the restarted connection is not the registered one")
	}
}

// ready waits for a connection's snapshot write to be recorded: the machine can read the
// snapshot a moment before the server marks it sent.
func ready(c *hostConn) bool {
	for range 100 {
		if c.siblingReady() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// A connection that waited to prove its key and went away meanwhile is never registered.
func TestAWaitingConnectionThatLeftIsNotAdmitted(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	key := newKey(t)
	real := startHost(t, r.h.srv.URL, "alice", "box1", key, answerGood)
	real.snapshot(t)
	original := r.conn("box1")
	gone := &hostConn{id: "box1", owner: "alice", gone: true}
	if r.s.admit(context.Background(), gone, 0) {
		t.Fatal("a connection whose handler finished was admitted")
	}
	if r.conn("box1") != original {
		t.Fatal("the live connection was replaced")
	}
}

// Pushes after a change happen off the request, and changes that pile up while one is being
// sent are folded into one more round.
func TestDirectoryPushesAreFoldedAndOrdered(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1", "box2")
	a := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	a.snapshot(t)
	b := startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerGood)
	b.snapshot(t)
	a.snapshot(t)
	for i := range 20 {
		if code, _ := r.h.do("PATCH", "/api/v1/devices/box2", "web:alice", `{"displayName":"n`+string(rune('a'+i))+`"}`); code != 204 {
			t.Fatalf("rename: %d", code)
		}
	}
	var last int64
	for {
		snap := a.snapshot(t)
		if snap.Revision < last {
			t.Fatalf("revision went back: %d after %d", snap.Revision, last)
		}
		last = snap.Revision
		if snap.Siblings[0].Name == "nt" {
			break
		}
	}
}

// The start_retry switch reaches machines, which start a CLI that did not start in time once more.
func TestSnapshotCarriesStartRetry(t *testing.T) {
	s := &Server{LocalMCP: true}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, false); snap.StartRetry == nil || *snap.StartRetry {
		t.Fatalf("start retry off: %v", snap.StartRetry)
	}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, true, false); snap.StartRetry == nil || !*snap.StartRetry {
		t.Fatalf("start retry on: %v", snap.StartRetry)
	}
	if !inDirectory(FeatureStartRetry) {
		t.Fatal("changing the start_retry switch must push the directory again")
	}
	if d := featureDefs[FeatureStartRetry]; !d.PerUser || d.EnabledByDefault || d.Label == "" {
		t.Fatalf("start_retry must be a per-user Labs switch, off by default: %+v", d)
	}
}

// mcp_apps is a web-only Labs switch: off by default, and not something machines are told.
func TestMCPAppsIsAWebLabsSwitch(t *testing.T) {
	if d := featureDefs[FeatureMCPApps]; !d.PerUser || d.EnabledByDefault || d.Label == "" || d.Reload {
		t.Fatalf("mcp_apps must be a per-user Labs switch, off by default: %+v", d)
	}
	if inDirectory(FeatureMCPApps) {
		t.Fatal("mcp_apps is read by the web client only")
	}
	if (Features{}).On(FeatureMCPApps) || !(Features{FeatureMCPApps: true}).On(FeatureMCPApps) {
		t.Fatal("mcp_apps follows the environment")
	}
}

// The cli_auto_update switch reaches machines, which update their CLIs by themselves only while
// it is on.
func TestSnapshotCarriesCLIAutoUpdate(t *testing.T) {
	s := &Server{LocalMCP: true}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, false); snap.CLIAutoUpdate == nil || *snap.CLIAutoUpdate {
		t.Fatalf("auto-update off: %v", snap.CLIAutoUpdate)
	}
	if snap := s.snapshotFor("alice", "box", 1, nil, false, false, false, false, false, false, true); snap.CLIAutoUpdate == nil || !*snap.CLIAutoUpdate {
		t.Fatalf("auto-update on: %v", snap.CLIAutoUpdate)
	}
	if !inDirectory(FeatureCLIAutoUpdate) {
		t.Fatal("changing the cli_auto_update switch must push the directory again")
	}
	if d := featureDefs[FeatureCLIAutoUpdate]; !d.PerUser || d.EnabledByDefault || d.Label == "" {
		t.Fatalf("cli_auto_update must be a per-user Labs switch, off by default: %+v", d)
	}
}
