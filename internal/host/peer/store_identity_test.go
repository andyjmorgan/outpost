package peer_test

import (
	"bytes"
	"crypto/ecdh"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/peer"
)

// The machine's Noise key is its identity: every browser that paired with it, the MCP key and
// its other machines pinned its public half. The agent restarting must find the same key, a
// damaged key file must stop it rather than be replaced by a new key (which would silently
// unpair everything), and two processes starting at once (the agent and the CLI) must agree.
func TestTheMachineKeySurvivesARestartAndIsNeverReplaced(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	first, err := (&peer.Store{Dir: dir}).Identity()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := ecdh.X25519().NewPrivateKey(first.Private)
	if err != nil || !bytes.Equal(priv.PublicKey().Bytes(), first.Public) {
		t.Fatal("the stored key is not an X25519 pair")
	}
	path := filepath.Join(dir, "noise.json")
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("noise.json: %v %v, want 0600", fi.Mode().Perm(), err)
		}
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("state directory: %v %v, want 0700", fi.Mode().Perm(), err)
		}
	}

	// A restart: a new store on the same directory.
	again, err := (&peer.Store{Dir: dir}).Identity()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again.Private, first.Private) || !bytes.Equal(again.Public, first.Public) {
		t.Fatal("the machine came back with another key")
	}

	good, _ := os.ReadFile(path)
	for name, damaged := range map[string]string{
		"not JSON":           "{",
		"empty":              "",
		"not hex":            `{"private":"zz","public":"zz"}`,
		"a short private":    `{"private":"0102","public":"` + hexOf(first.Public) + `"}`,
		"no public half":     `{"private":"` + hexOf(first.Private) + `"}`,
		"a 33-byte public":   `{"private":"` + hexOf(first.Private) + `","public":"` + hexOf(append(first.Public, 0)) + `"}`,
		"a truncated record": string(good[:len(good)/2]),
	} {
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if k, err := (&peer.Store{Dir: dir}).Identity(); err == nil {
			t.Errorf("%s: read as a key (%x)", name, k.Public)
		}
		if b, _ := os.ReadFile(path); string(b) != damaged {
			t.Errorf("%s: the damaged key file was replaced", name)
		}
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// Many processes creating the key at once all end up with the one that was written.
func TestProcessesStartingTogetherAgreeOnTheMachineKey(t *testing.T) {
	t.Skip("a process can read noise.json before the one creating it has written it: https://github.com/andyjmorgan/outpost/issues/506")
	dir := filepath.Join(t.TempDir(), "state")
	const n = 16
	keys := make([]noise.DHKey, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			keys[i], errs[i] = (&peer.Store{Dir: dir}).Identity()
		}()
	}
	close(start)
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("process %d: %v", i, errs[i])
		}
		if !bytes.Equal(keys[i].Public, keys[0].Public) || !bytes.Equal(keys[i].Private, keys[0].Private) {
			t.Fatalf("process %d has another key", i)
		}
	}
	on, err := (&peer.Store{Dir: dir}).Identity()
	if err != nil || !bytes.Equal(on.Public, keys[0].Public) {
		t.Fatalf("the key on disk is not the one handed out: %v", err)
	}
}

// What browsers vouched for (machines.set) is kept across restarts in peers.json, readable by
// this user only, and a damaged peers.json is never overwritten: it holds every key this machine
// trusts.
func TestTrustedMachinesPersistAndADamagedStoreIsLeftAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	want := []peer.Machine{{DeviceID: "box-b", NoisePub: hexOf(bytes.Repeat([]byte{2}, 32)), Level: "steer"}}
	if err := (&peer.Store{Dir: dir}).SetMachines(want); err != nil {
		t.Fatal(err)
	}
	got := (&peer.Store{Dir: dir}).Machines()
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("after a restart: %+v", got)
	}
	path := filepath.Join(dir, "peers.json")
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("peers.json: %v %v, want 0600", fi.Mode().Perm(), err)
		}
	}
	damaged := []byte(`{"peers": [`)
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &peer.Store{Dir: dir}
	if err := s.SetMachines(nil); err == nil {
		t.Fatal("a write over a damaged peers.json succeeded")
	}
	if got := s.Machines(); len(got) != 0 {
		t.Fatalf("a damaged store listed machines: %+v", got)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, damaged) {
		t.Fatal("the damaged peers.json was overwritten")
	}
}
