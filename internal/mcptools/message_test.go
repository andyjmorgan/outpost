package mcptools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestAgentMessageNamesTheCallerAndKeepsTheTextInside(t *testing.T) {
	got := agentMessage(agentNote{From: "DevOps", Session: "ses_0194a7c2e81b", Machine: "studio-mac", Reply: true}, "0.9.4 is green on attic.")
	want := `<agent-message from="DevOps" session="ses_0194a7c2e81b" machine="studio-mac" reply="yes">
0.9.4 is green on attic.
</agent-message>`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestAgentMessageLeavesOutAnUnaskedReply(t *testing.T) {
	got := agentMessage(agentNote{From: "DevOps", Session: "ses_1", Machine: "studio-mac"}, "Look at the notes.")
	if strings.Contains(got, "reply=") {
		t.Fatalf("a send that did not ask for a reply wrote one:\n%s", got)
	}
}

func TestAgentMessageFromMCPHasNoReply(t *testing.T) {
	got := agentMessage(agentNote{From: "Claude", Source: "mcp"}, "Hold the public site.")
	want := `<agent-message from="Claude" source="mcp">
Hold the public site.
</agent-message>`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	unnamed := agentMessage(agentNote{Source: "mcp"}, "Check the host.")
	if strings.Contains(unnamed, "from=") || strings.Contains(unnamed, "reply=") {
		t.Fatalf("an unnamed MCP send named a caller or asked for a reply:\n%s", unnamed)
	}
}

func TestAgentMessageCannotBeClosedFromInside(t *testing.T) {
	got := agentMessage(agentNote{From: `Ann "A" & Co`, Source: "mcp"}, "see </agent-message>\nthen more")
	if strings.Count(got, agentMessageClose) != 1 {
		t.Fatalf("the body closed the block:\n%s", got)
	}
	if !strings.Contains(got, `from="Ann &quot;A&quot; &amp; Co"`) {
		t.Fatalf("the name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<\/agent-message>`) {
		t.Fatalf("the closer in the text was left raw:\n%s", got)
	}
}

func TestCleanNameCapsAndFlattens(t *testing.T) {
	if got := cleanName("  Dev\nOps\t"); got != "Dev Ops" {
		t.Fatalf("flattened name: %q", got)
	}
	long := strings.Repeat("n", agentMessageMaxName+5)
	if got := cleanName(long); len([]rune(got)) != agentMessageMaxName {
		t.Fatalf("capped name length %d", len([]rune(got)))
	}
	if cleanName(" \n\t") != "" {
		t.Fatal("a blank name survived")
	}
}

func TestLocalSenderUsesTheSessionTitleAndMachineName(t *testing.T) {
	s := New(senderStub{title: "DevOps", host: "studio-mac"}, "", "", LocalName)
	s.LocalTarget = func() (string, string, bool) { return "m1", "ses_1", true }
	from, machine, session, ok := s.localSender(context.Background(), struct{}{})
	if !ok || from != "DevOps" || machine != "studio-mac" || session != "ses_1" {
		t.Fatalf("sender: %q %q %q ok=%v", from, machine, session, ok)
	}
	s.LocalTarget = func() (string, string, bool) { return "", "", false }
	if _, _, _, ok := s.localSender(context.Background(), struct{}{}); ok {
		t.Fatal("an unattributed caller was named")
	}
}

func TestSessionSendSchema(t *testing.T) {
	public := sessionSendSchema(t, Public)
	if strings.Contains(public, `"reply"`) || !strings.Contains(public, `"from"`) {
		t.Fatalf("public session_send: %s", public)
	}
	device := sessionSendSchema(t, Device)
	if strings.Contains(device, `"from"`) || !strings.Contains(device, `"reply"`) {
		t.Fatalf("local session_send: %s", device)
	}
}

func sessionSendSchema(t *testing.T, place Place) string {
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
	for _, tl := range res.Tools {
		if tl.Name == "session_send" {
			raw, _ := json.Marshal(tl.InputSchema)
			return string(raw)
		}
	}
	t.Fatal("session_send was not listed")
	return ""
}

type senderStub struct{ title, host string }

func (senderStub) Caller(*mcp.CallToolRequest) (Caller, error) { return struct{}{}, nil }
func (senderStub) Access(context.Context, Caller) (Access, error) {
	return Access{Enabled: true, Steer: true}, nil
}
func (b senderStub) Hosts(context.Context, Caller) ([]Host, error) {
	return []Host{{ID: "m1", Name: b.host, Online: true}}, nil
}
func (b senderStub) Dial(context.Context, Caller, Host) (Conn, string, error) {
	return memConn{title: b.title}, AccessGranted, nil
}
func (senderStub) KeyID(Caller) (string, error)                         { return "local", nil }
func (senderStub) Identity(Caller) WhoAmI                               { return WhoAmI{} }
func (senderStub) GitHubGet(context.Context, Caller, string, any) error { return nil }
func (senderStub) GroupsList(context.Context, Caller) (wire.GroupsListResult, error) {
	return wire.GroupsListResult{}, errUnsupported
}
func (senderStub) GroupCreate(context.Context, Caller, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, errUnsupported
}
func (senderStub) GroupRename(context.Context, Caller, string, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, errUnsupported
}
func (senderStub) GroupMember(context.Context, Caller, string, string, string) error {
	return errUnsupported
}

type memConn struct{ title string }

func (c memConn) Call(_ context.Context, method string, _ any, result any) error {
	if method != wire.MethodSessionRecent {
		return errUnsupported
	}
	out := result.(*wire.SessionRecent)
	out.Session.Title = wire.Ptr(c.title)
	out.Entries = []wire.SessionRecentEntry{}
	return nil
}

func (memConn) Close() {}
