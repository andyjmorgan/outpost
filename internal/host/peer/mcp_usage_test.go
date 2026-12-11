package peer

import (
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The usage switch arrives on the directory snapshot. Absent, and before this connection's
// snapshot, it is off. A restart keeps what was saved and still waits for the next snapshot.
func TestMCPUsageFollowsTheSnapshot(t *testing.T) {
	d := &Directory{Dir: t.TempDir(), Owner: "alice", DeviceID: "box"}
	if d.MCPUsageEnabled() {
		t.Fatal("before a snapshot")
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	if d.MCPUsageEnabled() {
		t.Fatal("absent is off")
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", MCPUsage: wire.Ptr(true), LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	if !d.MCPUsageEnabled() {
		t.Fatal("on")
	}
	again := &Directory{Dir: d.Dir, Owner: "alice", DeviceID: "box"}
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	if again.MCPUsageEnabled() {
		t.Fatal("a saved switch is not confirmed until this connection's snapshot")
	}
	again.mu.Lock()
	saved := again.st != nil && again.st.MCPUsage
	again.mu.Unlock()
	if !saved {
		t.Fatal("the switch was not kept")
	}
	if err := again.Apply(wire.DirectorySnapshotParams{Owner: "alice", MCPUsage: wire.Ptr(false), LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	if again.MCPUsageEnabled() {
		t.Fatal("turned off")
	}
}
