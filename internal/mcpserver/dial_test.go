package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/client/clienttest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// The service holds every account's connections, and anyone may enrol a machine. So it keeps
// nothing a machine sends that it did not ask for: not byte streams, not notifications, and
// not a second message while one is still arriving.
func TestTheServiceKeepsNothingAMachineSendsUnasked(t *testing.T) {
	keys, err := NewKeys([]byte(strings.Repeat("s", 32)))
	if err != nil {
		t.Fatal(err)
	}
	key, err := keys.For("alice")
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	t.Cleanup(func() { close(gone) })
	url, hostKey := clienttest.Serve(t, key.Public, func(m *clienttest.Machine) {
		req := m.NextCall()
		if req == nil {
			return
		}
		data := base64.StdEncoding.EncodeToString(make([]byte, 32<<10))
		for offset := int64(0); offset < 1<<20; offset += 32 << 10 {
			m.Notify(wire.MethodStreamData, wire.StreamDataParams{Channel: 7, Offset: offset, Data: data})
			m.Notify("test.note", map[string]any{"pad": data})
		}
		m.Answer(req, wire.HostInfoResult{})
		<-gone
	})
	s, err := New(context.Background(), Config{Outpost: url, Keys: keys, Verify: func(context.Context, string) (Identity, error) { return Identity{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, access, err := s.dial(ctx, user{Token: "t", Subject: "alice"}, relayHost{ID: clienttest.HostID, Name: "box", Online: true, HostKey: hex.EncodeToString(hostKey.Public)})
	if err != nil || access != mcptools.AccessGranted {
		t.Fatalf("dial: %s %v", access, err)
	}
	defer c.Close()
	if err := c.Call(ctx, wire.MethodHostInfo, nil, nil); err != nil {
		t.Fatalf("the call the machine answered after all it sent: %v", err)
	}
	// The answer came after the stream and the notifications, on the one read loop.
	if data, _ := c.Stream(7).Wait(ctx, c, func([]byte, bool) bool { return true }); len(data) != 0 {
		t.Fatalf("%d bytes of a stream nobody asked for were kept", len(data))
	}
	select {
	case msg := <-c.Notifications:
		t.Fatalf("a notification was kept: %s", msg.Method)
	case <-time.After(50 * time.Millisecond):
	}
}
