package mcptools

import (
	"context"
	"slices"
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

// The public server lists every tool, as before the registry; the device server leaves out the
// ones that need the account (whoami, GitHub), and every tool has a place.
func TestEachServerListsItsTools(t *testing.T) {
	all, public, device := listed(t, Both), listed(t, Public), listed(t, Device)
	if !slices.Equal(all, public) {
		t.Fatalf("the public list changed:\n%v\n%v", public, all)
	}
	for _, name := range all {
		p, ok := places[name]
		if !ok {
			t.Errorf("%s has no place", name)
		}
		if on := slices.Contains(device, name); on != (p&Device != 0) {
			t.Errorf("%s: on the device server %t, place %v", name, on, p)
		}
	}
	for _, name := range []string{"whoami", "github_repos_list", "github_branches_list"} {
		if slices.Contains(device, name) {
			t.Errorf("the device server lists %s", name)
		}
	}
}
