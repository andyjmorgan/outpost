package mcpserver

import "testing"

func TestPickPrefersIdsAndRefusesAmbiguousNames(t *testing.T) {
	hosts := []relayHost{{ID: "a1", Name: "b2"}, {ID: "b2", Name: "laptop"}, {ID: "c3", Name: "Laptop"}, {ID: "d4", Name: "desk"}}
	if h, err := pick(hosts, "b2"); err != nil || h.ID != "b2" {
		t.Fatalf("an id that is also a name: %+v %v", h, err)
	}
	if h, err := pick(hosts, "DESK"); err != nil || h.ID != "d4" {
		t.Fatalf("a unique name: %+v %v", h, err)
	}
	if _, err := pick(hosts, "laptop"); err == nil {
		t.Fatal("an ambiguous name picked a machine")
	}
	if _, err := pick(hosts, "nope"); err == nil {
		t.Fatal("an unknown machine picked one")
	}
}
