package conn_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The sender's name and icon go to the relay only while its pongs ask for them: an owner who
// has not turned the switch on keeps the agent's name on the machine, and a relay from before
// the switch never asks, so never sees fields it would refuse. A relay that asks and refuses
// them anyway still gets the alert.
func TestNotifyOperatorSendsTheSenderOnlyWhenAsked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		asks    bool
		refuses bool
		want    []string // what each call carried, in order: "sender" or "plain"
	}{
		{name: "not asked", want: []string{"plain"}},
		{name: "asked", asks: true, want: []string{"sender"}},
		{name: "asked, then refused", asks: true, refuses: true, want: []string{"sender", "plain"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := hubtest.New()
			t.Cleanup(hub.Close)
			hub.AgentIdentity.Store(tc.asks)
			var mu sync.Mutex
			var got []string
			hub.Answer = func(msg *wire.Message) *wire.Message {
				if msg.Method != wire.MethodHostNotifyOperator {
					return nil
				}
				var p wire.HostNotifyOperatorParams
				_ = json.Unmarshal(msg.Params, &p)
				mu.Lock()
				if p.AgentName != nil {
					got = append(got, "sender")
				} else {
					got = append(got, "plain")
				}
				mu.Unlock()
				if tc.refuses && p.AgentName != nil {
					return wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "invalid operator notification"))
				}
				if p.Message == nil || *p.Message != "Deploy finished." || wire.Val(p.Kind, "") != wire.NoticeKindInfo {
					return wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "lost the message"))
				}
				resp, _ := wire.NewResult(msg.ID, wire.EmptyResult{})
				return resp
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			client := conn.New(conn.Config{URL: hub.URL, DeviceID: "d", PingEvery: 20 * time.Millisecond,
				Hello: func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} }, Logf: t.Logf})
			done := make(chan struct{})
			go func() { _ = client.Run(ctx); close(done) }()
			defer func() { cancel(); <-done }()
			h, err := hub.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.WaitHello(ctx); err != nil {
				t.Fatal(err)
			}
			// Two pongs: the first has been read by the time the second is asked for.
			for h.Pings.Load() < 2 && ctx.Err() == nil {
				time.Sleep(5 * time.Millisecond)
			}
			const id = "agent_" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
			p := wire.HostNotifyOperatorParams{SessionID: wire.Ptr(id), Message: wire.Ptr("Deploy finished."), Kind: wire.Ptr(wire.NoticeKindInfo),
				AgentName: wire.Ptr("DevOps"), AgentIconURL: wire.Ptr("https://icons.example/devops-256.png")}
			if err := client.NotifyOperator(ctx, p); err != nil {
				t.Fatalf("alert lost: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("sent %v, want %v", got, tc.want)
			}
		})
	}
}
