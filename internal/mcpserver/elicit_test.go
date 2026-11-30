package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// post sends one JSON-RPC message the way a client on the older protocol does, and returns the
// answer's "error" member.
func post(t *testing.T, url, token, body string) map[string]any {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "data:")
		var msg struct {
			Error map[string]any `json:"error"`
			ID    any            `json:"id"`
		}
		if json.Unmarshal([]byte(line), &msg) == nil && msg.ID != nil {
			return msg.Error
		}
	}
	t.Fatalf("no answer in %q (%d)", raw, resp.StatusCode)
	return nil
}

// A client that says it takes links is sent to the approval page by the protocol itself, whether
// it says so with each request or said so when it opened. Any other gets no error, so the tool
// answers with the link as before.
func TestApprovalIsAnElicitationOnlyForClientsThatTakeLinks(t *testing.T) {
	keys, err := NewKeys([]byte(strings.Repeat("ab", 32)))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), Config{
		PublicURL: "http://mcp.test", WebURL: "https://outpost.test", Keys: keys, Version: "test",
		Verify: func(_ context.Context, token string) (Identity, error) {
			if token == "" {
				return Identity{}, errors.New("no token")
			}
			return Identity{Subject: "user-1", Client: token, Session: "sid-1", Expiry: time.Now().Add(time.Hour)}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.extend = func(srv *mcp.Server) {
		mcp.AddTool(srv, &mcp.Tool{Name: "ask"}, func(_ context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
			u, err := userOf(req)
			if err != nil {
				return nil, nil, err
			}
			ask, err := s.approval(u, req)
			if ask == nil && err == nil {
				ask = &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "the link is in the answer"}}}
			}
			return ask, nil, err
		})
	}
	web := httptest.NewServer(s.Handler())
	defer web.Close()

	// The current protocol: what the client can do travels with each request, the question
	// comes back in the answer, and the client calls again once the person has been.
	var asked *mcp.ElicitParams
	call := func(azp string, opts *mcp.ClientOptions) string {
		t.Helper()
		c := mcp.NewClient(&mcp.Implementation{Name: azp, Version: "1"}, opts)
		cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: web.URL + Path, HTTPClient: &http.Client{Transport: bearer{azp}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "ask"})
		if err != nil {
			t.Fatalf("%s: %v", azp, err)
		}
		if len(res.Content) == 0 {
			t.Fatalf("%s: an answer with nothing in it: %+v", azp, res)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	got := call("takes-links", &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = r.Params
			return &mcp.ElicitResult{Action: "accept"}, nil
		},
	})
	u := user{Subject: "user-1", Client: "takes-links", Session: "sid-1"}
	key, _ := s.key(u)
	if asked == nil || asked.Mode != "url" || asked.URL != s.approveURL(u, key) || asked.ElicitationID == "" || !strings.HasPrefix(asked.URL, "https://outpost.test/grant#") {
		t.Fatalf("a client that takes links was asked %+v", asked)
	}
	// Still unapproved when the person comes back: the answer carries the link, and nobody is
	// sent round again.
	if got != "the link is in the answer" {
		t.Fatalf("the call asked again answered %q", got)
	}
	asked = nil
	if got := call("plain", nil); got != "the link is in the answer" || asked != nil {
		t.Fatalf("a client that does not take links: %q, asked %+v", got, asked)
	}

	// The older protocol: the client says what it can do once, when it opens.
	const ask = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ask","arguments":{}}}`
	open := func(azp, caps string) {
		post(t, web.URL+Path, azp, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":`+caps+`,"clientInfo":{"name":"`+azp+`","version":"1"}}}`)
	}
	if e := post(t, web.URL+Path, "old-unopened", ask); e != nil {
		t.Fatalf("a connection never seen opening: %v", e)
	}
	open("old-links", `{"elicitation":{"form":{},"url":{}}}`)
	if e := post(t, web.URL+Path, "old-links", ask); e == nil || e["code"] != float64(mcp.CodeURLElicitationRequired) {
		t.Fatalf("an older client that takes links: %v", e)
	}
	open("old-plain", `{"elicitation":{}}`)
	if e := post(t, web.URL+Path, "old-plain", ask); e != nil {
		t.Fatalf("an older client that does not: %v", e)
	}
}
