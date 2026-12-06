package mcptools

import (
	"sync/atomic"
	"testing"
	"time"
)

// A tool call over many machines works with a few at a time, and still answers for each in
// the order they were listed.
func TestEachWorksWithAFewMachinesAtATime(t *testing.T) {
	hosts := make([]relayHost, 10*hostsAtOnce)
	for i := range hosts {
		hosts[i].ID = string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	var now, most atomic.Int32
	out := each(hosts, func(h relayHost) string {
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		return h.ID
	})
	if got := most.Load(); got != hostsAtOnce {
		t.Fatalf("%d machines were worked with at once; the bound is %d", got, hostsAtOnce)
	}
	for i, id := range out {
		if id != hosts[i].ID {
			t.Fatalf("answer %d is %q's, want %q's", i, id, hosts[i].ID)
		}
	}
	if got := each(nil, func(relayHost) int { return 1 }); len(got) != 0 {
		t.Fatalf("no machines: %v", got)
	}
}
