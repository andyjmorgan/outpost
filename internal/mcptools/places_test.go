package mcptools

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func listed(t *testing.T, place Place) []string {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := (&Tools{}).Server(place, nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	return names
}

// Each server lists exactly the tools assigned to it.
func TestEachServerListsItsTools(t *testing.T) {
	all, public, device := listed(t, Both), listed(t, Public), listed(t, Device)
	for _, name := range all {
		p, ok := places[name]
		if !ok {
			t.Errorf("%s has no place", name)
		}
		if on := slices.Contains(public, name); on != (p&Public != 0) {
			t.Errorf("%s: on the public server %t, place %v", name, on, p)
		}
		if on := slices.Contains(device, name); on != (p&Device != 0) {
			t.Errorf("%s: on the device server %t, place %v", name, on, p)
		}
	}
	// The device server serves everything: named agents have it alone once it reaches the
	// account's other machines.
	if !slices.Equal(device, all) {
		t.Fatalf("the device list:\n%v\n%v", device, all)
	}
	if !slices.Contains(device, "notify_operator") || slices.Contains(public, "notify_operator") {
		t.Fatal("notify_operator belongs on the host stdio server only")
	}
}

// Both servers tell the model to use outpost-local first, and the public one only as a fallback.
func TestTheInstructionsPutOutpostLocalFirst(t *testing.T) {
	if !strings.Contains(PublicInstructions, "Always use outpost-local first") || !strings.Contains(PublicInstructions, "only when outpost-local is not available") {
		t.Errorf("public: %s", PublicInstructions)
	}
	if !strings.Contains(DeviceInstructions, "Always use these first") || !strings.Contains(DeviceInstructions, "public server only for") {
		t.Errorf("device: %s", DeviceInstructions)
	}
}
