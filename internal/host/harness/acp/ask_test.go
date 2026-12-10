//go:build unix

package acp

import (
	"errors"
	"os/exec"
	"testing"
)

// An agent that says other things before it answers: a line that is not the protocol, a
// notification, and a request of its own under the id the answer will have. It answers
// initialize only from a client with no capabilities.
const asked = `read hello
echo 'a warning'
echo '{"jsonrpc":"2.0","method":"_fake/note","params":{}}'
echo '{"jsonrpc":"2.0","id":1,"method":"_fake/asks","params":{}}'
case "$hello" in
*'"clientCapabilities":{}'*) echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}' ;;
*) exit 1 ;;
esac
read question
case "$HOW" in
refuse) echo '{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"no"}}' ;;
quit) ;;
*) echo '{"jsonrpc":"2.0","id":2,"result":{"answer":"yes"}}' ;;
esac
`

func TestAsk(t *testing.T) {
	ask := func(how string, check func() error) (string, int, error) {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", asked)
		cmd.Env = []string{"PATH=/bin:/usr/bin", "HOW=" + how}
		var hello struct{ ProtocolVersion int }
		var result struct{ Answer string }
		err := Ask(t.Context(), "Fake CLI", cmd, &hello, check, "_fake/question", &result)
		return result.Answer, hello.ProtocolVersion, err
	}
	fine := func() error { return nil }
	if answer, version, err := ask("", fine); err != nil || answer != "yes" || version != 1 {
		t.Fatalf("answer %q from version %d: %v", answer, version, err)
	}
	var refused *CallError
	if _, _, err := ask("refuse", fine); !errors.As(err, &refused) || refused.Code != -32000 || err.Error() != "_fake/question: no (-32000)" {
		t.Fatalf("refusal: %v", err)
	}
	if _, _, err := ask("quit", fine); err == nil || err.Error() != "Fake CLI exited before answering _fake/question" {
		t.Fatalf("exit: %v", err)
	}
	unfit := errors.New("not an agent to ask")
	if answer, _, err := ask("", func() error { return unfit }); err != unfit || answer != "" {
		t.Fatalf("an agent that was refused: %q %v", answer, err)
	}
	if err := Ask(t.Context(), "Fake CLI", exec.Command("/nonexistent/agent"), nil, fine, "_fake/question", nil); err == nil {
		t.Fatal("asked a program that is not there")
	}
}
