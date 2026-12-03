package server

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// A host that answers and closes at once (the auth.token refusal does this) must have its
// answer reach the browser before the close. The relay used to race the two and sometimes
// drop the queued answer, leaving the browser with only a close.
func TestQueuedFramesReachTheClientBeforeTheClose(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`)
	host, _ := h.host("host:alice", "box1")
	time.Sleep(50 * time.Millisecond)
	const frames = 8
	for run := range 40 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/api/v1/clients/connect?host=box1&ticket=" + h.ticket("web:alice")
		cli, _, err := websocket.Dial(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The client speaks first so the host learns its channel once it is registered.
		if err := cli.Write(ctx, websocket.MessageBinary, []byte{sc.KindOpen, '{', '}'}); err != nil {
			t.Fatal(err)
		}
		_, in, err := readHost(ctx, host)
		if err != nil || len(in) < 5 {
			t.Fatalf("host read: %v", err)
		}
		ch := binary.BigEndian.Uint32(in)
		for i := range frames {
			out := binary.BigEndian.AppendUint32(nil, ch)
			out = append(out, sc.KindTransport)
			out = fmt.Appendf(out, "frame %d", i)
			if err := host.Write(ctx, websocket.MessageBinary, out); err != nil {
				t.Fatal(err)
			}
		}
		closing := append(binary.BigEndian.AppendUint32(nil, ch), sc.KindClose)
		if err := host.Write(ctx, websocket.MessageBinary, append(closing, "refused"...)); err != nil {
			t.Fatal(err)
		}
		for i := range frames {
			_, got, err := cli.Read(ctx)
			if err != nil {
				t.Fatalf("run %d: frame %d never arrived: %v", run, i, err)
			}
			if want := fmt.Sprintf("frame %d", i); got[0] != sc.KindTransport || string(got[1:]) != want {
				t.Fatalf("run %d: got %q, want %q", run, got[1:], want)
			}
		}
		_, got, err := cli.Read(ctx)
		if err != nil || len(got) == 0 || got[0] != sc.KindClose || string(got[1:]) != "refused" {
			t.Fatalf("run %d: no close reason after the frames: %q %v", run, got, err)
		}
		cli.CloseNow()
		// The relay tells the host the client has gone; skip that before the next run.
		for {
			_, in, err := readHost(ctx, host)
			if err != nil {
				t.Fatal(err)
			}
			if len(in) >= 5 && binary.BigEndian.Uint32(in) == ch && in[4] == sc.KindClose {
				break
			}
		}
		cancel()
	}
}
