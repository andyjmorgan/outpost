package agent

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestAgentZIP(t *testing.T) {
	data, err := zipAgent([]byte(`{"version":1,"id":"navi"}`))
	if err != nil {
		t.Fatal(err)
	}
	ar, err := unzipAgent(data)
	if err != nil || ar.ID != "navi" {
		t.Fatalf("round trip: %v %v", ar, err)
	}
	v2, _ := zipAgent([]byte(`{"version":2,"id":"navi"}`))
	if _, err := unzipAgent(v2); err != nil {
		t.Fatalf("version 2: %v", err)
	}
	archive := func(entries ...string) []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for _, name := range entries {
			f, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte(`{"version":1}`)); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	future, _ := zipAgent([]byte(`{"version":3}`))
	badCRC := bytes.Clone(data)
	badCRC[bytes.Index(badCRC, []byte("agent.json"))+len("agent.json")+2] ^= 1
	for name, invalid := range map[string][]byte{"unknown version": future, "truncated": data[:10], "corrupt": badCRC, "traversal": archive("../agent.json"), "extra file": archive("agent.json", "other"), "empty": archive()} {
		if _, err := unzipAgent(invalid); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAgentTransfersAreOwnerOnly(t *testing.T) {
	for _, method := range []string{wire.MethodAgentsBackup, wire.MethodAgentsRestore, wire.MethodAgentsFinishMove, wire.MethodAgentsApplyTimers, wire.MethodAgentsPendingTimers} {
		if peer.ScopeFor(method) != peer.ScopeAdmin || peer.SiblingMethodLevel(method) != "" {
			t.Errorf("%s exposed", method)
		}
	}
}
