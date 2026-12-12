package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/coder/websocket"
)

// Without a sender the payload is exactly what it always was; with one it gets a title,
// mutable-content, a thread per session and the agent for the phone's extension to draw.
func TestAPNSPayloadSender(t *testing.T) {
	const id = "agent_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	sid := wire.Ptr(id)
	for _, tc := range []struct {
		name  string
		alert pushAlert
		want  string
	}{
		{"message", pushAlert{text: "Deploy finished.", hostID: "m", sessionID: sid},
			`{"aps":{"alert":"Deploy finished.","sound":"default"},"hostId":"m","sessionId":"` + id + `"}`},
		{"reminder", pushAlert{reason: wire.NoticeReasonReminder, hostID: "m", sessionID: sid},
			`{"aps":{"alert":{"loc-key":"notice.reminder"},"sound":"default"},"hostId":"m","sessionId":"` + id + `","reason":"reminder"}`},
		{"lifecycle", pushAlert{text: alertText[wire.AttentionQuestion], attention: wire.AttentionQuestion},
			`{"aps":{"alert":"A session has a question for you","sound":"default"},"attention":"question"}`},
		// A sender about no session has nothing to group by or open, and is left out.
		{"sender without a session", pushAlert{text: "Hi", agentName: "DevOps", agentIcon: "https://i.example/a.png"},
			`{"aps":{"alert":"Hi","sound":"default"}}`},
		{"message with sender", pushAlert{text: "Deploy finished.", hostID: "m", sessionID: sid, agentName: "DevOps", agentIcon: "https://s3.andrewmorgan.ai/mcp-icons/devops-256.png"},
			`{"aps":{"alert":{"body":"Deploy finished.","title":"DevOps"},"mutable-content":1,"sound":"default","thread-id":"` + id + `"},"hostId":"m","sessionId":"` + id +
				`","agent":{"name":"DevOps","iconUrl":"https://s3.andrewmorgan.ai/mcp-icons/devops-256.png"}}`},
		{"reminder with sender", pushAlert{reason: wire.NoticeReasonReminder, hostID: "m", sessionID: sid, agentName: "DevOps"},
			`{"aps":{"alert":{"loc-key":"notice.reminder","title":"DevOps"},"mutable-content":1,"sound":"default","thread-id":"` + id + `"},"hostId":"m","sessionId":"` + id +
				`","reason":"reminder","agent":{"name":"DevOps"}}`},
		{"generic ping from a plain session", pushAlert{text: "Your Outpost agent needs your attention.", hostID: "m", sessionID: sid, requestID: wire.Ptr("req_0123456789abcdef0123456789abcdef"), agentName: "Claude Code"},
			`{"aps":{"alert":{"body":"Your Outpost agent needs your attention.","title":"Claude Code"},"mutable-content":1,"sound":"default","thread-id":"` + id + `"},"hostId":"m","sessionId":"` + id +
				`","requestId":"req_0123456789abcdef0123456789abcdef","agent":{"name":"Claude Code"}}`},
	} {
		got, err := apnsPayload(tc.alert)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// The relay takes the sender from any agent, checks it, and puts it on the push. A ping
// always asks for it. It is not a Labs switch.
func TestNotifyOperatorSender(t *testing.T) {
	a, _ := testAPNS(t)
	sent := make(chan string, 8)
	a.client.Transport = appleTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		sent <- string(b)
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{FeatureAPNS: true}, APNS: a, LocalMCP: true}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	h := &harness{t, srv}
	if code, _ := h.do("PUT", "/api/v1/push/installations/"+installID, "web:alice", `{"token":"aa","environment":"sandbox"}`); code != 204 {
		t.Fatal(code)
	}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"machine"}`); code != 200 {
		t.Fatal(code)
	}
	ws, _ := h.host("host:alice", "machine")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	call := func(n int, params string) string {
		t.Helper()
		msg := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"host.notifyOperator","params":%s}`, n, params)
		if params == "" {
			msg = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"host.ping","params":{}}`, n)
		}
		if err := ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		_, b, err := readHost(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	push := func() string {
		t.Helper()
		select {
		case got := <-sent:
			return got
		case <-ctx.Done():
			t.Fatal("no push")
			return ""
		}
	}
	const id = "agent_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const icon = "https://s3.andrewmorgan.ai/mcp-icons/devops-256.png"
	withSender := fmt.Sprintf(`{"message":"Deploy finished.","sessionId":%q,"kind":"info","agentName":"DevOps","agentIconUrl":%q}`, id, icon)
	plain := `{"aps":{"alert":"Deploy finished.","sound":"default"},"hostId":"machine","sessionId":"` + id + `"}`

	// On for everyone: the pong asks for the sender. A person cannot turn it off in Labs.
	if code, _ := h.do("PUT", "/api/v1/features/options/agent_push_identity", "web:alice", `{"on":false}`); code != 404 {
		t.Fatalf("still a Labs switch: %d", code)
	}
	if pong := call(1, ""); !strings.Contains(pong, `"pushAgentIdentity":true`) {
		t.Fatalf("pong: %s", pong)
	}
	if res := call(4, withSender); !strings.Contains(res, `"result":{}`) {
		t.Fatal(res)
	}
	want := `{"aps":{"alert":{"body":"Deploy finished.","title":"DevOps"},"mutable-content":1,"sound":"default","thread-id":"` + id + `"},"hostId":"machine","sessionId":"` + id +
		`","agent":{"name":"DevOps","iconUrl":"` + icon + `"}}`
	if got := push(); got != want {
		t.Fatalf("sender:\n got %s\nwant %s", got, want)
	}
	// No sender: the push is as it was.
	if res := call(5, fmt.Sprintf(`{"message":"Deploy finished.","sessionId":%q,"kind":"info"}`, id)); !strings.Contains(res, `"result":{}`) {
		t.Fatal(res)
	}
	if got := push(); got != plain {
		t.Fatalf("no sender:\n got %s\nwant %s", got, plain)
	}

	for n, params := range []string{
		`{"message":"Hi","agentName":"DevOps"}`, // a message needs a session anyway
		`{"agentName":"DevOps"}`,                // a sender needs a session
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentIconUrl":%q}`, id, icon),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":""}`, id),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":%q}`, id, strings.Repeat("a", 65)),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":"two\nlines"}`, id),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":"A","agentIconUrl":"http://i.example/a.png"}`, id),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":"A","agentIconUrl":"https://i.example/%s"}`, id, strings.Repeat("a", 500)),
		fmt.Sprintf(`{"message":"Hi","sessionId":%q,"agentName":"A","agentIcon":"https://i.example/a.png"}`, id), // unknown field
	} {
		if res := call(10+n, params); !strings.Contains(res, `"code":422`) {
			t.Errorf("%s: %s", params, res)
		}
	}
	select {
	case got := <-sent:
		t.Fatalf("a refused alert was sent: %s", got)
	default:
	}
}
