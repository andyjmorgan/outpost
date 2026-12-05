package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// relayHost is a fake machine that proves its key and also sends and reads relay frames.
type relayHost struct {
	*fakeHost
	frames chan []byte
	// replies are the relay's answers to the machine's own requests, and its other messages
	// that are neither host.prove nor a directory.
	replies chan *wire.Message
}

// startRelayHost connects a proven machine whose binary frames are collected. It reads its own
// socket (fakeHost's reader is replaced).
func startRelayHost(t *testing.T, r *dirRig, owner, id string) *relayHost {
	t.Helper()
	return startRelayHostWith(t, r, owner, id, newKey(t), answerGood)
}

// startRelayHostWith is startRelayHost for a machine with the key given, answering host.prove
// as told. Only one that answers well is waited for until it is ready.
func startRelayHostWith(t *testing.T, r *dirRig, owner, id string, key noise.DHKey, answer string) *relayHost {
	t.Helper()
	ws, _, err := dialHost(t, r.h.srv.URL, "host:"+owner, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	f := &fakeHost{ws: ws, snapshots: make(chan wire.DirectorySnapshotParams, 16), closed: make(chan error, 1)}
	h := &relayHost{fakeHost: f, frames: make(chan []byte, 1024), replies: make(chan *wire.Message, 1024)}
	go func() {
		for {
			typ, data, err := ws.Read(context.Background())
			if err != nil {
				f.closed <- err
				return
			}
			if typ == websocket.MessageBinary {
				select {
				case h.frames <- data:
				default:
				}
				continue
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
				go f.prove(&msg, owner, id, key, answer)
			default:
				select {
				case h.replies <- &msg:
				default:
				}
			}
		}
	}()
	if answer != answerGood {
		return h
	}
	f.snapshot(t)
	if c := r.conn(id); c == nil || !ready(c) {
		t.Fatalf("%s is not ready", id)
	}
	return h
}

// ask sends the relay one of the machine's own requests and returns its answer.
func (h *relayHost) ask(t *testing.T, method, params string) *wire.Message {
	t.Helper()
	id := `"` + method + ":" + wire.NewUUID() + `"`
	if err := h.ws.Write(context.Background(), websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":`+id+`,"method":"`+method+`","params":`+params+`}`)); err != nil {
		t.Fatal(err)
	}
	return h.reply(t, id)
}

// reply waits for the relay's answer to the request with this id (as JSON).
func (h *relayHost) reply(t *testing.T, id string) *wire.Message {
	t.Helper()
	for {
		select {
		case msg := <-h.replies:
			if string(msg.ID) == id {
				return msg
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no answer to %s", id)
		}
	}
}

func (h *relayHost) sendFrame(ch uint32, kind byte, payload []byte) {
	b := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(b, ch)
	b[4] = kind
	_ = h.ws.Write(context.Background(), websocket.MessageBinary, append(b, payload...))
}

func (h *relayHost) dial(ch uint32, target string) {
	p, _ := json.Marshal(map[string]string{"target": target})
	h.sendFrame(ch, sc.KindDial, p)
}

func (h *relayHost) frame(t *testing.T) (uint32, byte, []byte) {
	t.Helper()
	select {
	case b := <-h.frames:
		return binary.BigEndian.Uint32(b), b[4], b[5:]
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	return 0, 0, nil
}

func (h *relayHost) noFrame(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case b := <-h.frames:
		t.Fatalf("an unexpected frame: kind %d %q", b[4], b[5:])
	case <-time.After(wait):
	}
}

func siblingRig(t *testing.T, siblingAccess bool) *dirRig {
	r := newDirRig(t, nil)
	r.s.SiblingAccess = siblingAccess
	return r
}

const dialCh = sc.DialBit | 1

// The relay opens a channel between two of an account's proven machines and forwards frames
// both ways without reading them.
func TestTheRelayBridgesTwoProvenMachines(t *testing.T) {
	r := siblingRig(t, true)
	r.enrol("alice", "box1", "box2")
	a := startRelayHost(t, r, "alice", "box1")
	b := startRelayHost(t, r, "alice", "box2")
	a.dial(dialCh, "box2")
	ch, kind, open := b.frame(t)
	var o struct {
		V       int    `json:"v"`
		Sibling string `json:"sibling"`
		Pattern string `json:"pattern"`
	}
	json.Unmarshal(open, &o)
	if kind != sc.KindOpen || o.Sibling != "box1" || o.Pattern != "IK" || ch&sc.DialBit != 0 {
		t.Fatalf("the target got kind %d %s on %d", kind, open, ch)
	}
	a.sendFrame(dialCh, sc.KindHandshake, []byte("hello"))
	if c, k, p := b.frame(t); c != ch || k != sc.KindHandshake || string(p) != "hello" {
		t.Fatalf("forwarded: %d %d %q", c, k, p)
	}
	b.sendFrame(ch, sc.KindTransport, []byte("back"))
	if c, k, p := a.frame(t); c != dialCh || k != sc.KindTransport || string(p) != "back" {
		t.Fatalf("returned: %d %d %q", c, k, p)
	}
	// One end hangs up: the other is told, once.
	b.sendFrame(ch, sc.KindClose, []byte("done"))
	if c, k, p := a.frame(t); c != dialCh || k != sc.KindClose || string(p) != "done" {
		t.Fatalf("close: %d %d %q", c, k, p)
	}
	b.noFrame(t, 100*time.Millisecond)
	// One machine going away closes its channels at the other.
	a.dial(dialCh+1, "box2")
	ch2, _, _ := b.frame(t)
	a.ws.Close(websocket.StatusNormalClosure, "")
	if c, k, p := b.frame(t); c != ch2 || k != sc.KindClose || string(p) != sc.ReasonHostGone {
		t.Fatalf("host gone: %d %d %q", c, k, p)
	}
}

// CHECK 1 refuses: the switch off, another account's machine, an unknown or offline target,
// itself, and a channel id without the dial bit.
func TestTheRelayRefusesDialsItShouldNot(t *testing.T) {
	off := siblingRig(t, false)
	off.enrol("alice", "box1", "box2")
	a := startRelayHost(t, off, "alice", "box1")
	startRelayHost(t, off, "alice", "box2")
	a.dial(dialCh, "box2")
	if _, k, p := a.frame(t); k != sc.KindClose || string(p) != sc.ReasonSiblingOff {
		t.Fatalf("switch off: %d %q", k, p)
	}

	r := siblingRig(t, true)
	r.enrol("alice", "box1", "box2")
	r.enrol("bob", "bobbox")
	a = startRelayHost(t, r, "alice", "box1")
	bob := startRelayHost(t, r, "bob", "bobbox")
	for target, want := range map[string]string{"bobbox": sc.ReasonTargetOffline, "box2": sc.ReasonTargetOffline, "nobody": sc.ReasonTargetOffline, "box1": sc.ReasonNotAllowed} {
		a.dial(dialCh, target)
		if _, k, p := a.frame(t); k != sc.KindClose || string(p) != want {
			t.Fatalf("to %s: %d %q, want %s", target, k, p, want)
		}
	}
	bob.noFrame(t, 100*time.Millisecond)
	a.dial(1, "box2")
	if _, k, p := a.frame(t); k != sc.KindClose || string(p) != sc.ReasonProtocolError {
		t.Fatalf("without the dial bit: %d %q", k, p)
	}
}

// A machine back online is not reachable until it has proved its key and been sent its
// directory on its new connection.
func TestATargetMustCatchUpBeforeItIsReached(t *testing.T) {
	r := siblingRig(t, true)
	r.enrol("alice", "box1", "box2")
	a := startRelayHost(t, r, "alice", "box1")
	b := startRelayHost(t, r, "alice", "box2")
	// Let the word of box2's proof reach the server first: it would push the directory again
	// and undo the next line.
	time.Sleep(200 * time.Millisecond)
	r.conn("box2").snapshotSent.Store(false)
	a.dial(dialCh, "box2")
	if _, k, p := a.frame(t); k != sc.KindClose || string(p) != sc.ReasonNotAllowed {
		t.Fatalf("before its snapshot: %d %q", k, p)
	}
	b.noFrame(t, 100*time.Millisecond)
	r.conn("box2").snapshotSent.Store(true)
	a.dial(dialCh+1, "box2")
	if _, k, _ := b.frame(t); k != sc.KindOpen {
		t.Fatalf("after its snapshot: %d", k)
	}
}

// A target that does not read fills its own queue and loses the channel; the source's socket
// keeps working.
func TestASlowTargetDoesNotStallTheSource(t *testing.T) {
	r := siblingRig(t, true)
	r.enrol("alice", "box1", "box2", "box3")
	a := startRelayHost(t, r, "alice", "box1")
	b := startRelayHost(t, r, "alice", "box2")
	c := startRelayHost(t, r, "alice", "box3")
	a.dial(dialCh, "box2")
	b.frame(t)
	// box2 stops reading: its link fills (the socket write blocks) and then overflows.
	stalled := r.conn("box2")
	stalled.wmu.Lock()
	defer stalled.wmu.Unlock()
	big := make([]byte, 1024)
	done := make(chan struct{})
	go func() {
		for range linkQueue + 64 {
			a.sendFrame(dialCh, sc.KindTransport, big)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the source's sends blocked")
	}
	if _, k, p := a.frame(t); k != sc.KindClose || string(p) != sc.ReasonBackpressure {
		t.Fatalf("the overflowing channel: %d %q", k, p)
	}
	// The source's read loop is still serving: another channel opens at once.
	a.dial(dialCh+1, "box3")
	if _, k, _ := c.frame(t); k != sc.KindOpen {
		t.Fatalf("another channel: %d", k)
	}
}

// The level API: a signed-in console user sets a level; an outside app may not.
func TestLevelsAreSetOnlyFromTheConsole(t *testing.T) {
	r := newDirRig(t, nil)
	r.s.Auth = appAuth{}
	r.enrol("alice", "box1", "box2")
	f := startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerGood)
	startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood).snapshot(t)
	before := f.snapshot(t)
	for _, c := range []struct {
		token, body string
		want        int
	}{
		{"app:alice", `{"level":"steer"}`, 401},
		{"web:bob", `{"level":"steer"}`, 404},
		{"web:alice", `{"level":"admin"}`, 400},
		{"web:alice", `{"level":"steer"}`, 204},
	} {
		if code, _ := r.h.do("PUT", "/api/v1/devices/box1/level", c.token, c.body); code != c.want {
			t.Fatalf("%s %s: %d, want %d", c.token, c.body, code, c.want)
		}
	}
	if d := r.device("box1"); d.Level != LevelSteer {
		t.Fatalf("stored: %+v", d)
	}
	for {
		snap := f.snapshot(t)
		if snap.Revision > before.Revision && snap.Siblings[0].Level == wire.MachineLevelSteer {
			break
		}
	}
	// An outside app still lists machines (the relay token), as before.
	if code, _ := r.h.do("GET", "/api/v1/hosts", "app:alice", ""); code != 200 {
		t.Fatalf("list as an outside app: %d", code)
	}
	if code, _ := r.h.do("GET", "/api/v1/access-events", "app:alice", ""); code != 401 {
		t.Fatalf("access events as an outside app: %d", code)
	}
}

// There are two levels. A machine stored at the retired "terminal" is reported as steer, in the
// listing and to the account's other machines, and an app that still asks for terminal has
// steer saved.
func TestTheRetiredTerminalLevelIsSteer(t *testing.T) {
	r := siblingRig(t, true)
	r.enrol("alice", "box1", "box2")
	startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood).snapshot(t)
	f := startHost(t, r.h.srv.URL, "alice", "box2", newKey(t), answerGood)
	// told waits for box2 to be told box1's level is want, and fails on any other level
	// but the one it had before.
	told := func(want, before wire.MachineLevel) {
		t.Helper()
		for {
			snap := f.snapshot(t)
			if len(snap.Siblings) != 1 {
				continue
			}
			switch snap.Siblings[0].Level {
			case want:
				return
			case before:
			default:
				t.Fatalf("box2 was told box1 is at %q", snap.Siblings[0].Level)
			}
		}
	}
	told(wire.MachineLevelView, wire.MachineLevelView)

	// A row from when there were three levels: stored as it was, reported as steer.
	if found, err := r.store.SetLevel(context.Background(), "alice", "box1", LevelTerminal); err != nil || !found {
		t.Fatalf("storing the retired level: %t %v", found, err)
	}
	r.s.directoryChanged("alice")
	if d := r.device("box1"); d.Level != LevelTerminal {
		t.Fatalf("the row was rewritten: %q", d.Level)
	}
	if l := r.list("alice")["box1"]; l.Level != LevelSteer {
		t.Fatalf("a machine stored at terminal lists as %q", l.Level)
	}
	told(wire.MachineLevelSteer, wire.MachineLevelView)

	// Asked for by an older app: taken, saved as steer.
	if code, _ := r.h.do("PUT", "/api/v1/devices/box1/level", "web:alice", `{"level":"view"}`); code != 204 {
		t.Fatalf("back to view: %d", code)
	}
	told(wire.MachineLevelView, wire.MachineLevelSteer)
	if code, _ := r.h.do("PUT", "/api/v1/devices/box1/level", "web:alice", `{"level":"terminal"}`); code != 204 {
		t.Fatalf("an older app asking for terminal: %d", code)
	}
	if d := r.device("box1"); d.Level != LevelSteer {
		t.Fatalf("terminal was saved as %q", d.Level)
	}
	if l := r.list("alice")["box1"]; l.Level != LevelSteer {
		t.Fatalf("after asking for terminal the machine lists as %q", l.Level)
	}
	told(wire.MachineLevelSteer, wire.MachineLevelView)
}

// Setting a level clears a key change the listing showed.
func TestSettingALevelClearsAKeyChange(t *testing.T) {
	r := newDirRig(t, nil)
	r.enrol("alice", "box1")
	f := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	f.snapshot(t)
	f.ws.Close(websocket.StatusNormalClosure, "")
	r.eventually("alice", func(l map[string]listedHost) bool { return !l["box1"].Online })
	g := startHost(t, r.h.srv.URL, "alice", "box1", newKey(t), answerGood)
	g.snapshot(t)
	if l := r.list("alice")["box1"]; l.Access != "changed" {
		t.Fatalf("after a key change: %+v", l)
	}
	if code, _ := r.h.do("PUT", "/api/v1/devices/box1/level", "web:alice", `{"level":"view"}`); code != 204 {
		t.Fatalf("set: %d", code)
	}
	if l := r.list("alice")["box1"]; l.Access != "applied" {
		t.Fatalf("after setting a level: %+v", l)
	}
}

func TestOlderHostsCanSendRetiredAccessReports(t *testing.T) {
	r := siblingRig(t, true)
	r.enrol("alice", "box1")
	h := startRelayHost(t, r, "alice", "box1")
	report, err := wire.NewNotification("host.access", map[string]any{"events": []map[string]any{{
		"at": time.Now().UTC().Format(time.RFC3339), "source": "box2", "class": "view",
		"method": "sessions.watch", "outcome": "allowed", "count": 1,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	h.send(report)
	h.dial(dialCh, "box1")
	if _, kind, reason := h.frame(t); kind != sc.KindClose || string(reason) != sc.ReasonNotAllowed {
		t.Fatalf("dial after legacy report: %d %q", kind, reason)
	}
	if code, body := r.h.do("GET", "/api/v1/access-events", "web:alice", ""); code != 200 || strings.TrimSpace(body) != `{"events":[]}` {
		t.Fatalf("legacy feed: %d %s", code, body)
	}
}

// appAuth also accepts an outside app's token ("app:<owner>") where the relay token is taken.
type appAuth struct{ tokenAuth }

func (a appAuth) RelayToken(ctx context.Context, t string) (string, error) {
	if owner, ok := strings.CutPrefix(t, "app:"); ok && owner != "" {
		return owner, nil
	}
	return a.tokenAuth.RelayToken(ctx, t)
}
