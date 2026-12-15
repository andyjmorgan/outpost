//go:build unix

// They check Unix file modes.

package peer_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

func sibling(t *testing.T, id, level string) (wire.DirectorySibling, []byte) {
	k, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	return wire.DirectorySibling{DeviceID: id, Name: id, NoisePub: hex.EncodeToString(k.Public), Level: wire.MachineLevel(level)}, k.Public
}

// vouch has a browser vouch for each sibling under the key the directory lists, at level.
func vouch(d *peer.Directory, level string, sibs ...wire.DirectorySibling) {
	var list []peer.Machine
	for _, s := range sibs {
		list = append(list, peer.Machine{DeviceID: s.DeviceID, NoisePub: s.NoisePub, Level: level})
	}
	d.SetTrusted(list)
}

// The control plane's directory arrives in the clear and by itself opens nothing: a machine it
// names counts only once a trusted browser has vouched for that machine under the same key, and
// then at the lower of the two levels. So a control plane that lists a key of its own at
// terminal gets nowhere, and it can lower or remove a machine but never raise one.
func TestTheDirectoryAloneOpensNothing(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	listed, _ := sibling(t, "box2", "terminal")
	snapshot := func(s ...wire.DirectorySibling) {
		t.Helper()
		if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Relay: wire.Ptr(true), SiblingAccess: true, Siblings: s}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot(listed)
	if d.SiblingByID("box2") != nil || len(d.Siblings()) != 0 || !d.Listed("box2") || len(d.Named()) != 1 {
		t.Fatalf("a machine only the directory names: %+v", d.Siblings())
	}
	// Vouched for under another key (the browser pinned the real machine; the directory lists
	// an impostor's key under its id): still nothing.
	other, _ := sibling(t, "box2", "terminal")
	vouch(d, "terminal", other)
	if d.SiblingByID("box2") != nil {
		t.Fatal("a machine listed under a key the browser did not vouch for")
	}
	// Vouched for at view: the directory saying terminal does not raise it.
	vouch(d, "view", listed)
	if s := d.SiblingByID("box2"); s == nil || s.Level != "view" {
		t.Fatalf("vouched at view, listed at terminal: %+v", s)
	}
	// The directory may lower it, and remove it.
	vouch(d, "terminal", listed)
	lowered := listed
	lowered.Level = "view"
	snapshot(lowered)
	if s := d.SiblingByID("box2"); s == nil || s.Level != "view" {
		t.Fatalf("vouched at terminal, listed at view: %+v", s)
	}
	snapshot()
	if d.SiblingByID("box2") != nil {
		t.Fatal("a machine the directory no longer lists")
	}
	// What changed is reported, for closing channels: a new level, a new key, a removal.
	a, _ := sibling(t, "box3", "view")
	b, _ := sibling(t, "box4", "view")
	vouch(d, "view", a, b)
	a2, _ := sibling(t, "box3", "view")
	changed := d.SetTrusted([]peer.Machine{{DeviceID: "box3", NoisePub: a2.NoisePub, Level: "view"}})
	slices.Sort(changed)
	if !slices.Equal(changed, []string{"box3", "box4"}) {
		t.Fatalf("changed: %v", changed)
	}
}

func TestTheDirectoryIsKeptAndReloadedForThisAccountAndDeviceOnly(t *testing.T) {
	dir := t.TempDir()
	b, bPub := sibling(t, "box2", "steer")
	d := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1"}
	if d.Ready() || d.Sibling(bPub) != nil {
		t.Fatal("an empty directory is ready or knows a key")
	}
	self, _ := sibling(t, "box1", "view")
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 4, LocalMCP: true, Siblings: []wire.DirectorySibling{b, self}}); err != nil {
		t.Fatal(err)
	}
	if !d.Ready() || d.Revision() != 4 {
		t.Fatal("not ready after a snapshot")
	}
	if s := d.Sibling(bPub); s == nil || s.DeviceID != "box2" || s.Level != "steer" {
		t.Fatalf("lookup: %+v", s)
	}
	if len(d.Named()) != 1 {
		t.Fatalf("this machine listed itself: %+v", d.Named())
	}
	if local, sib := d.Switches(); !local || sib {
		t.Fatalf("switches: %t %t", local, sib)
	}
	// A new connection must be sent a snapshot before the cache counts again.
	d.Disconnected()
	if d.Ready() {
		t.Fatal("still ready after the socket ended")
	}
	// After a restart the cache is back, but not ready.
	again := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1"}
	if err := again.Load(); err != nil || again.Sibling(bPub) == nil || again.Ready() {
		t.Fatalf("reloaded: %v %+v ready=%t", err, again.Named(), again.Ready())
	}
	// Another account's or another device's process ignores it.
	for _, other := range []*peer.Directory{{Dir: dir, Owner: "bob", DeviceID: "box1"}, {Dir: dir, Owner: "alice", DeviceID: "box9"}} {
		if err := other.Load(); err != nil || other.Sibling(bPub) != nil {
			t.Fatalf("%s/%s read the cache: %v", other.Owner, other.DeviceID, err)
		}
	}
	// A snapshot for another account is refused and changes nothing.
	if err := again.Apply(wire.DirectorySnapshotParams{Owner: "bob", Revision: 9}); err == nil || again.Revision() != 4 {
		t.Fatalf("another account's snapshot: %v, revision %d", err, again.Revision())
	}
}

func TestAgentMigrationRequiresACurrentSnapshot(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "dev"}
	snap := wire.DirectorySnapshotParams{Owner: "alice", AgentMigration: wire.Ptr(true)}
	if err := d.Apply(snap); err != nil || !d.AgentMigrationEnabled() {
		t.Fatalf("opt in: %v", err)
	}
	d.Disconnected()
	if d.AgentMigrationEnabled() {
		t.Fatal("relied on stale account setting")
	}
	snap.AgentMigration = nil
	if err := d.Apply(snap); err != nil || d.AgentMigrationEnabled() {
		t.Fatalf("missing flag: %v", err)
	}
}

func TestALowerRevisionIsStillApplied(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	b, bPub := sibling(t, "box2", "terminal")
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 50, Siblings: []wire.DirectorySibling{b}}); err != nil {
		t.Fatal(err)
	}
	// The database was restored to before box2 joined: the older state is the truth now.
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 3, Siblings: []wire.DirectorySibling{}}); err != nil {
		t.Fatal(err)
	}
	if d.Revision() != 3 || d.Sibling(bPub) != nil {
		t.Fatalf("revision %d, box2 %+v", d.Revision(), d.Sibling(bPub))
	}
}

func TestSnapshotsReportWhichSiblingsChanged(t *testing.T) {
	var heard [][]string
	d := &peer.Directory{Owner: "alice", DeviceID: "box1", Changed: func(ids []string) { heard = append(heard, ids) }}
	b, _ := sibling(t, "box2", "view")
	c, _ := sibling(t, "box3", "view")
	e, _ := sibling(t, "box4", "view")
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Siblings: []wire.DirectorySibling{b, c, e}})
	// box2 raised to steer, box3 removed, box4 re-keyed.
	b.Level = "steer"
	e2, _ := sibling(t, "box4", "view")
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 2, Siblings: []wire.DirectorySibling{b, e2}})
	// Nothing changed.
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 3, Siblings: []wire.DirectorySibling{b, e2}})
	if len(heard) != 1 {
		t.Fatalf("heard %v", heard)
	}
	got := slices.Sorted(slices.Values(heard[0]))
	if !slices.Equal(got, []string{"box2", "box3", "box4"}) {
		t.Fatalf("changed: %v", got)
	}
}

func TestBadSiblingsAreDropped(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	good, _ := sibling(t, "box2", "view")
	dup, _ := sibling(t, "box2", "terminal")
	badLevel, _ := sibling(t, "box3", "admin")
	short := wire.DirectorySibling{DeviceID: "box4", NoisePub: "abcd", Level: "view"}
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Siblings: []wire.DirectorySibling{good, dup, badLevel, short}})
	if s := d.Named(); len(s) != 1 || s[0].Level != "view" {
		t.Fatalf("siblings: %+v", s)
	}
}

func TestEnrollingAgainWipesTheDirectory(t *testing.T) {
	dir := t.TempDir()
	d := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1"}
	b, bPub := sibling(t, "box2", "view")
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Siblings: []wire.DirectorySibling{b}})
	if err := peer.WipeDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if err := peer.WipeDirectory(dir); err != nil {
		t.Fatalf("wiping twice: %v", err)
	}
	again := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1"}
	if again.Load(); again.Sibling(bPub) != nil {
		t.Fatal("the directory survived enrolling again")
	}
}

// An agent from before the directory reads the same state directory: peers.json is never
// touched by it, and the new file sits alongside.
func TestTheDirectoryLeavesPeersJSONAlone(t *testing.T) {
	dir := t.TempDir()
	store := &peer.Store{Dir: dir}
	if _, err := store.Add("client1", make([]byte, 32), "browser", peer.AllScopes); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1"}
	b, _ := sibling(t, "box2", "terminal")
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Siblings: []wire.DirectorySibling{b}}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "peers.json"))
	if string(before) != string(after) {
		t.Fatal("the directory changed peers.json")
	}
	// The store (as an older agent has it) still reads the directory as before, and lists no
	// sibling.
	old := &peer.Store{Dir: dir}
	if l := old.List(); len(l) != 1 || l[0].ClientID != "client1" {
		t.Fatalf("peers after the directory: %+v", l)
	}
	if info, err := os.Stat(filepath.Join(dir, peer.DirectoryFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("directory.json: %v %v", info, err)
	}
}

func TestProveAnswersWhatTheServerChecks(t *testing.T) {
	static, _ := sc.GenerateKeypair()
	eph, _ := sc.GenerateKeypair()
	nonce := make([]byte, 32)
	res, err := peer.Prove(static, "box1", "alice", wire.HostProveParams{Nonce: hex.EncodeToString(nonce), Ephemeral: hex.EncodeToString(eph.Public)})
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := hex.DecodeString(res.PublicKey)
	mac, _ := hex.DecodeString(res.MAC)
	if err := sc.VerifyProof(eph.Private, eph.Public, pub, nonce, mac, "box1", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Prove(static, "box1", "alice", wire.HostProveParams{Nonce: "zz", Ephemeral: hex.EncodeToString(eph.Public)}); err == nil {
		t.Fatal("bad params accepted")
	}
}

// A snapshot that cannot be written to disk still applies: it is the truth, and only a restart
// (which waits for a fresh one) would see the older file.
func TestASnapshotAppliesEvenWhenItCannotBeSaved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // a file where the directory should be
		t.Fatal(err)
	}
	var heard []string
	d := &peer.Directory{Dir: dir, Owner: "alice", DeviceID: "box1", Changed: func(ids []string) { heard = ids }}
	b, bPub := sibling(t, "box2", "view")
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Siblings: []wire.DirectorySibling{b}}); err == nil {
		t.Fatal("no error for a snapshot that was not saved")
	}
	if !d.Ready() || d.Sibling(bPub) == nil {
		t.Fatal("an unsaved snapshot was not applied")
	}
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 2, Siblings: []wire.DirectorySibling{}})
	if d.Sibling(bPub) != nil || len(heard) != 1 {
		t.Fatalf("a removal that could not be saved: %v", heard)
	}
}

// Wakes and schedules carry who set them: a named agent here always may fire them (re-keying
// and the outside-app MCP setting change nothing), a sibling while its level lets it steer, and
// a grant id stored before typed callers still reads as the grant.
func TestWhoMayStillWake(t *testing.T) {
	store := &peer.Store{Dir: t.TempDir()}
	k, _ := sc.GenerateKeypair()
	if _, err := store.Add("grant-1", k.Public, "MCP", []string{peer.ScopeView, peer.ScopeSteer}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add("viewer", k.Public, "MCP", []string{peer.ScopeView}); err != nil {
		t.Fatal(err)
	}
	d := &peer.Directory{Dir: t.TempDir(), Owner: "alice", DeviceID: "box1"}
	steer, _ := sibling(t, "box2", "steer")
	view, _ := sibling(t, "box3", "view")
	term, _ := sibling(t, "box4", "terminal")
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Siblings: []wire.DirectorySibling{steer, view, term}}); err != nil {
		t.Fatal(err)
	}
	vouch(d, "terminal", steer, view, term)
	can := peer.CanWake(store, d)
	for stored, want := range map[string]bool{
		"local:box1":   true,
		"sibling:box2": true,
		"sibling:box3": false,
		"sibling:box4": true,
		"sibling:gone": false,
		"grant-1":      true, // a raw client id, as stored before
		"viewer":       false,
		"unknown":      false,
	} {
		if got := can(stored); got != want {
			t.Errorf("%s: %t, want %t", stored, got, want)
		}
	}
	// With no directory (the outside-app MCP off, or none yet) local wakes still fire.
	if !peer.CanWake(store, nil)("local:box1") || peer.CanWake(store, nil)("sibling:box2") {
		t.Fatal("without a directory")
	}
}
