package mcpserver

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The hosted service is stateless and can never send a list_changed notification, so it must
// not advertise one: a 2026-07-28 client would otherwise park a subscriptions/listen stream on
// it until something in between cancels it (#536).
func TestHostedServerAdvertisesNoListChanged(t *testing.T) {
	ctx := context.Background()
	s, err := New(ctx, Config{Outpost: "http://127.0.0.1:1", Verify: func(context.Context, string) (Identity, error) {
		return Identity{Subject: "alice", Client: "client", Expiry: time.Now().Add(time.Hour)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	var listens atomic.Int32
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		// A client that wants list_changed, as claude.ai and Claude Code do.
		ToolListChangedHandler:     func(context.Context, *mcp.ToolListChangedRequest) {},
		PromptListChangedHandler:   func(context.Context, *mcp.PromptListChangedRequest) {},
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) {},
	})
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: hs.URL + Path,
		HTTPClient: &http.Client{Transport: countListens{&listens}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	init := cs.InitializeResult()
	if init.ProtocolVersion < "2026-07-28" {
		t.Fatalf("negotiated %q; this test needs subscriptions/listen", init.ProtocolVersion)
	}
	caps := init.Capabilities
	if caps == nil || caps.Tools == nil {
		t.Fatalf("tools not advertised: %+v", caps)
	}
	if caps.Tools.ListChanged {
		t.Error("tools.listChanged advertised by a stateless server")
	}
	if caps.Prompts != nil || caps.Resources != nil {
		t.Errorf("prompts or resources advertised: %+v %+v", caps.Prompts, caps.Resources)
	}
	if caps.Logging == nil {
		t.Error("logging, the SDK default, is no longer advertised")
	}
	if n := listens.Load(); n != 0 {
		t.Errorf("client opened %d subscriptions/listen streams", n)
	}
	if _, err := cs.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

type countListens struct{ n *atomic.Int32 }

func (c countListens) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer caller-token")
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if bytes.Contains(body, []byte(`"subscriptions/listen"`)) {
			c.n.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	return http.DefaultTransport.RoundTrip(r)
}
