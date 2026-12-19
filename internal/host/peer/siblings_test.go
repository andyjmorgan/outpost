package peer_test

import (
	"encoding/hex"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Every method a channel can carry and every session command kind has a place for another
// machine: a level, or never. A new one fails here until it is placed.
func TestEveryMethodAndCommandHasASiblingClass(t *testing.T) {
	sets := []map[string]bool{peer.SiblingView, peer.SiblingSteer, peer.SiblingTerminal, peer.SiblingNever}
	checked := 0
	for _, m := range wire.Methods {
		if m.Direction == "agent" || m.Notification {
			continue // the agent's own messages to the control plane, and notifications
		}
		n := 0
		for _, s := range sets {
			if s[m.Name] {
				n++
			}
		}
		// The control plane's socket methods never reach a channel's router.
		if n == 0 && slices.Contains([]string{wire.MethodHostProve, wire.MethodHostPing, wire.MethodHostAuth}, m.Name) {
			continue
		}
		checked++
		if n != 1 {
			t.Errorf("%s is placed %d times for other machines", m.Name, n)
		}
	}
	if checked < 60 {
		t.Fatalf("only %d methods checked", checked)
	}
	for _, op := range session.CommandOps {
		if never := peer.SiblingNeverCommands[op]; never == (peer.SiblingCommandLevel(op) != "") {
			t.Errorf("command %s must have one level for other machines, or be refused: never %v, level %q", op, never, peer.SiblingCommandLevel(op))
		}
	}
	for op := range peer.SiblingNeverCommands {
		if peer.SiblingAllows("steer", wire.MethodCommand, op) {
			t.Errorf("another machine may send %s", op)
		}
	}
	// Admin never reaches another machine.
	for m := range peer.SiblingNever {
		if peer.SiblingAllows("steer", m, "") {
			t.Errorf("%s is allowed", m)
		}
	}
	for _, m := range []string{wire.MethodSessionSubscribe, wire.MethodSessionPage, wire.MethodFilesRead, wire.MethodGitDiff, wire.MethodProcessList} {
		if peer.SiblingAllows("view", m, "") {
			t.Errorf("view reaches %s", m)
		}
	}
}

func TestEachLevelIsAFixedCaller(t *testing.T) {
	for level, want := range map[string][]string{
		"view":  {peer.ScopeView},
		"steer": {peer.ScopeView, peer.ScopeSteer, peer.ScopeFiles, peer.ScopeTerminal},
		// The old third level is steer under its old name.
		"terminal": {peer.ScopeView, peer.ScopeSteer, peer.ScopeFiles, peer.ScopeTerminal},
		"":         nil,
	} {
		c := peer.SiblingCaller("box2", level)
		if !slices.Equal(c.Scopes, want) || c.Kind != rpc.CallerSibling || c.Device != "box2" || c.Has(peer.ScopeAdmin) {
			t.Errorf("%s: %+v", level, c)
		}
		if s, ok := c.Stored(); !ok || s != "sibling:box2" {
			t.Errorf("stored as %q", s)
		}
	}
	if !peer.SiblingAllows("steer", wire.MethodCommand, "session.start") || !peer.SiblingAllows("steer", wire.MethodCommand, "session.delete") ||
		!peer.SiblingAllows("steer", wire.MethodCommand, session.ReloadCapability) || peer.SiblingAllows("view", wire.MethodCommand, session.ReloadCapability) ||
		peer.SiblingAllows("view", wire.MethodCommand, "turn.send") || peer.SiblingAllows("steer", wire.MethodCommand, "made.up") {
		t.Fatal("command kinds")
	}
	// At view, a machine may send only answering and dropping a question, which the machine
	// that keeps it refuses unless the person handed that question to the caller's agent
	// (#503). Snoozing, handing over and everything else still need steer or are refused.
	for _, op := range []string{"question.answer", "question.drop"} {
		if !peer.SiblingAllows("view", wire.MethodCommand, op) || !peer.SiblingAllows("steer", wire.MethodCommand, op) {
			t.Errorf("%s: view and steer may send it", op)
		}
	}
	for _, op := range session.CommandOps {
		if op != "question.answer" && op != "question.drop" && peer.SiblingAllows("view", wire.MethodCommand, op) {
			t.Errorf("view may send %s", op)
		}
	}
	if peer.SiblingAllows("view", wire.MethodCommand, "question.snooze") || peer.SiblingAllows("steer", wire.MethodCommand, "question.delegate") {
		t.Fatal("snooze needs steer, and no machine hands a question over")
	}
	// There are two levels: steer reaches terminals and files, and view neither.
	for _, m := range []string{wire.MethodTerminalOpen, wire.MethodFilesWrite, wire.MethodGitDiff} {
		if !peer.SiblingAllows("steer", m, "") || !peer.SiblingAllows("terminal", m, "") || peer.SiblingAllows("view", m, "") {
			t.Errorf("%s: steer and its old name reach it, view does not", m)
		}
	}
}

// siblingTable is a machine with box2 in its directory at level, and its relay socket captured.
func siblingTable(t *testing.T, box2 noise.DHKey, level string, siblingAccess bool) (*peer.Table, chan []byte) {
	t.Helper()
	static, _ := sc.GenerateKeypair()
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, Relay: wire.Ptr(true), SiblingAccess: siblingAccess, LocalMCP: true,
		Siblings: []wire.DirectorySibling{{DeviceID: "box2", Name: "box2", NoisePub: hex.EncodeToString(box2.Public), Level: wire.MachineLevel(level)}}}); err != nil {
		t.Fatal(err)
	}
	d.SetTrusted([]peer.Machine{{DeviceID: "box2", NoisePub: hex.EncodeToString(box2.Public), Level: "terminal"}})
	tbl := &peer.Table{HostID: "box1", Static: static, Store: &peer.Store{Dir: t.TempDir()}, Router: rpc.NewRouter(), Directory: d}
	out := make(chan []byte, 16)
	tbl.Attach(func(b []byte) error { out <- b; return nil })
	t.Cleanup(tbl.Detach)
	return tbl, out
}

func next(t *testing.T, out chan []byte) (byte, []byte) {
	t.Helper()
	select {
	case b := <-out:
		_, kind, payload, _ := sc.SplitFrame(b)
		return kind, payload
	case <-time.After(5 * time.Second):
		t.Fatal("nothing sent")
	}
	return 0, nil
}

// open plays the relay and the calling machine: an open naming box2, then the first handshake
// message under key.
func open(t *testing.T, tbl *peer.Table, ch uint32, key noise.DHKey) {
	o, _ := json.Marshal(map[string]any{"v": 1, "sibling": "box2", "pattern": "IK"})
	tbl.HandleFrame(sc.Frame(ch, sc.KindOpen, o))
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: "IK", Initiator: true, Static: key, PeerStatic: tbl.Static.Public, Prologue: sc.SiblingPrologue("box2", "box1")})
	if err != nil {
		t.Fatal(err)
	}
	msg1, _, _, _ := hs.WriteMessage(nil, nil)
	tbl.HandleFrame(sc.Frame(ch, sc.KindHandshake, msg1))
}

// The key a sibling channel proves must be the one the directory lists for the machine the
// relay names: any other key (another machine's, a browser's) is refused.
func TestAnUnknownKeyIsRefusedOnASiblingChannel(t *testing.T) {
	box2, _ := sc.GenerateKeypair()
	tbl, out := siblingTable(t, box2, "view", true)
	impostor, _ := sc.GenerateKeypair()
	open(t, tbl, 7, impostor)
	if k, p := next(t, out); k != sc.KindClose || string(p) != sc.ReasonUnknownSibling {
		t.Fatalf("an unknown key: %d %q", k, p)
	}
	// The listed key gets the handshake answer (on a fresh channel: the refused one may still be
	// closing).
	open(t, tbl, 8, box2)
	if k, _ := next(t, out); k != sc.KindHandshake {
		t.Fatalf("the listed key: %d", k)
	}
}

// The control plane names a machine of its own at terminal and opens a channel as it. No
// browser vouched for that machine, so the channel is refused before any call is read.
func TestAMachineOnlyTheDirectoryNamesIsRefused(t *testing.T) {
	relays, _ := sc.GenerateKeypair()
	tbl, out := siblingTable(t, relays, "terminal", true)
	tbl.Directory.SetTrusted(nil)
	open(t, tbl, 7, relays)
	if k, p := next(t, out); k != sc.KindClose || string(p) != sc.ReasonUnknownSibling {
		t.Fatalf("a machine no browser vouched for: %d %q", k, p)
	}
}

func TestSiblingChannelsNeedTheSwitch(t *testing.T) {
	box2, _ := sc.GenerateKeypair()
	tbl, out := siblingTable(t, box2, "terminal", false)
	open(t, tbl, 7, box2)
	if k, p := next(t, out); k != sc.KindClose || string(p) != sc.ReasonSiblingOff {
		t.Fatalf("with siblingAccess off: %d %q", k, p)
	}
}
