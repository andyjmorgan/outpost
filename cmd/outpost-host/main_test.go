package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/config"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/enrol"
	"github.com/andyjmorgan/outpost/internal/host/update"
)

func TestConfigWireLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OUTPOST_CONFIG_DIR", dir)
	path := filepath.Join(dir, config.SettingsFile)
	if err := cmdConfig([]string{"--wire-log"}); err != nil {
		t.Fatal(err)
	}
	if enabled, err := config.WireLog(dir, false); !enabled || err != nil {
		t.Fatalf("wireLog = %t, %v", enabled, err)
	}
	if err := os.WriteFile(path, []byte(`{"future":[1,2],"wireLog":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig([]string{"--wire-log=false"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	var saved struct {
		Future []int
	}
	if err != nil || json.Unmarshal(data, &saved) != nil || len(saved.Future) != 2 {
		t.Fatalf("lost other settings: %q, %v", data, err)
	}
	if enabled, err := config.WireLog(dir, true); enabled || err != nil {
		t.Fatalf("wireLog = %t, %v", enabled, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig([]string{"--wire-log=true"}); err == nil {
		t.Fatal("overwrote a malformed file")
	}
}

func TestStablePromptURL(t *testing.T) {
	for socket, want := range map[string]string{
		"wss://outpost.test/team/api/v1/hosts/connect?ticket=ignore": "https://outpost.test/team/api/v1/agents/stable-prompt",
		"ws://127.0.0.1:8080/ws":                                     "http://127.0.0.1:8080/api/v1/agents/stable-prompt",
	} {
		got, err := stablePromptURL(socket)
		if err != nil || got != want {
			t.Errorf("stablePromptURL(%q) = %q, %v; want %q", socket, got, err, want)
		}
	}
}

// busySeq answers with each Hold in turn, then the last one for good, naming a running turn
// "Librarian".
func busySeq(holds ...update.Hold) (func(context.Context) (update.Hold, []string, error), *int) {
	calls := new(int)
	return func(context.Context) (update.Hold, []string, error) {
		h := holds[min(*calls, len(holds)-1)]
		*calls++
		var names []string
		if !h.Quiet() {
			names = []string{"Librarian"}
		}
		return h, names, nil
	}, calls
}

func TestUpdateWaitsForRunningTurns(t *testing.T) {
	ctx := context.Background()
	soon := time.Now().Add(time.Minute)

	busy, calls := busySeq(update.Hold{})
	var out strings.Builder
	if err := waitQuiet(ctx, busy, false, soon, time.Minute, time.Millisecond, &out); err != nil || out.Len() != 0 || *calls != 1 {
		t.Fatalf("nothing running: %v, %q, %d checks", err, out.String(), *calls)
	}

	// A turn finishes, another starts while it waits, then that one finishes: it goes only
	// once a check finds nothing running.
	busy, calls = busySeq(update.Hold{Turns: 1}, update.Hold{}, update.Hold{Turns: 1}, update.Hold{})
	out.Reset()
	if err := waitQuiet(ctx, busy, false, soon, time.Minute, time.Millisecond, &out); err != nil {
		t.Fatalf("waiting: %v", err)
	}
	if *calls != 2 || !strings.Contains(out.String(), "waiting for 1 turn running (Librarian)…") {
		t.Fatalf("after %d checks: %q", *calls, out.String())
	}
	busy, calls = busySeq(update.Hold{Background: 2}, update.Hold{Turns: 1}, update.Hold{})
	out.Reset()
	if err := waitQuiet(ctx, busy, false, soon, time.Minute, time.Millisecond, &out); err != nil || *calls != 3 {
		t.Fatalf("background tasks are waited for too: %v after %d checks", err, *calls)
	}
}

func TestUpdateGivesUpAfterTheWait(t *testing.T) {
	busy, calls := busySeq(update.Hold{Turns: 1})
	var out strings.Builder
	start := time.Now()
	err := waitQuiet(context.Background(), busy, false, start.Add(30*time.Millisecond), 30*time.Minute, time.Millisecond, &out)
	if err == nil || !strings.Contains(err.Error(), "still 1 turn running (Librarian) after waiting 30m0s") ||
		!strings.Contains(err.Error(), "--wait") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("timed out: %v", err)
	}
	if *calls < 2 || time.Since(start) < 30*time.Millisecond {
		t.Fatalf("gave up after %d checks, %s", *calls, time.Since(start))
	}
	// --wait 0 checks once.
	busy, calls = busySeq(update.Hold{Turns: 1})
	if err := waitQuiet(context.Background(), busy, false, time.Now(), 0, time.Millisecond, &out); err == nil || *calls != 1 {
		t.Fatalf("--wait 0: %v after %d checks", err, *calls)
	}
}

func TestUpdateStopsWaitingOnInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	busy, _ := busySeq(update.Hold{Turns: 1})
	if err := waitQuiet(ctx, busy, false, time.Now().Add(time.Minute), time.Minute, time.Hour, io.Discard); err == nil {
		t.Fatal("went ahead after an interrupt")
	}
}

func TestUpdateRefusesWhileASessionNeedsYou(t *testing.T) {
	busy, calls := busySeq(update.Hold{NeedYou: 1})
	err := waitQuiet(context.Background(), busy, false, time.Now().Add(time.Minute), time.Minute, time.Millisecond, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "1 session needs you") || !strings.Contains(err.Error(), "--force") || *calls != 1 {
		t.Fatalf("a session waiting on you needs --force at once: %v", err)
	}
	// A running turn that comes to ask the person while it waits is still waited for.
	busy, _ = busySeq(update.Hold{Turns: 1}, update.Hold{NeedYou: 1}, update.Hold{})
	if err := waitQuiet(context.Background(), busy, false, time.Now().Add(time.Minute), time.Minute, time.Millisecond, io.Discard); err != nil {
		t.Fatalf("waiting through a request: %v", err)
	}
}

// --force restarts at once, as before, with a warning.
func TestUpdateForceDoesNotWait(t *testing.T) {
	for _, h := range []update.Hold{{Turns: 2}, {Background: 1}, {NeedYou: 1}} {
		busy, calls := busySeq(h)
		var warn strings.Builder
		if err := waitQuiet(context.Background(), busy, true, time.Now().Add(time.Minute), time.Minute, time.Hour, &warn); err != nil ||
			*calls != 1 || !strings.Contains(warn.String(), "warning: restarting although "+h.String()) {
			t.Fatalf("--force with %s: %v, %q", h, err, warn.String())
		}
	}
	fail := func(context.Context) (update.Hold, []string, error) { return update.Hold{}, nil, errors.New("locked") }
	if err := waitQuiet(context.Background(), fail, true, time.Now(), 0, time.Hour, io.Discard); err != nil {
		t.Fatalf("--force when the sessions cannot be read: %v", err)
	}
}

// Without --force, sessions that cannot be read are not taken as quiet.
func TestUpdateUnreadableSessionsHoldTheRestart(t *testing.T) {
	n := 0
	flaky := func(context.Context) (update.Hold, []string, error) {
		if n++; n == 1 {
			return update.Hold{}, nil, errors.New("database is locked")
		}
		return update.Hold{}, nil, nil
	}
	if err := waitQuiet(context.Background(), flaky, false, time.Now().Add(time.Minute), time.Minute, time.Millisecond, io.Discard); err != nil || n != 2 {
		t.Fatalf("read again: %v after %d reads", err, n)
	}
	fail := func(context.Context) (update.Hold, []string, error) {
		return update.Hold{}, nil, errors.New("database is locked")
	}
	if err := waitQuiet(context.Background(), fail, false, time.Now().Add(20*time.Millisecond), time.Minute, time.Millisecond, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "cannot tell") {
		t.Fatalf("unreadable until the end: %v", err)
	}
}

func TestStatusSaysWhatAnUpdateWaitsFor(t *testing.T) {
	got := waitingNote(&update.State{Waiting: "2 sessions need you", WaitingFor: "v0.1.250"})
	if got != "waiting — 2 sessions need you (v0.1.250 goes in after); " {
		t.Fatalf("waitingNote = %q", got)
	}
	if waitingNote(&update.State{}) != "" || waitingNote(nil) != "" {
		t.Fatal("a note with nothing to wait for")
	}
}

func TestTheControlPlaneCannotMoveAnEnrolledMachinesIssuer(t *testing.T) {
	const plane, own, other = "https://relay.example", "https://id.example/realms/a", "https://evil.example/realms/a"
	enrolled := enrolment{ControlPlane: plane, Issuer: own}
	for _, tc := range []struct {
		name                         string
		was                          enrolment
		explicit, named, plane, want string
	}{
		{"a new machine takes the control plane's", enrolment{}, "", other, plane, other},
		{"a new machine with none named takes the default", enrolment{}, "", "", plane, config.DefaultIssuer},
		{"an enrolled machine keeps its own", enrolled, "", other, plane, own},
		{"the flag moves it", enrolled, other + "/", other, plane, other},
		{"another control plane names its own", enrolled, "", other, "https://second.example", other},
	} {
		if got := tc.was.issuer(tc.explicit, tc.named, tc.plane); got != tc.want {
			t.Errorf("%s: issuer = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUnenrolRemovesTheSignIn(t *testing.T) {
	dir := t.TempDir()
	dev := &config.Device{
		DeviceID: "box", Issuer: "https://id.example", ControlPlane: "https://cp.example",
		ClientID: "outpost-host", CredentialStore: "file",
	}
	if err := config.SaveDevice(dir, dev); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "noise.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := config.OpenStore(dir, "file", dev.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set("refresh-token"); err != nil {
		t.Fatal(err)
	}
	if err := forgetLocalSignIn(dir, dev); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadDevice(dir); !errors.Is(err, config.ErrNotEnrolled) {
		t.Fatalf("device.json: %v", err)
	}
	if _, err := st.Get(); !errors.Is(err, config.ErrNoToken) {
		t.Fatalf("refresh token: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "status.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "noise.json")); err != nil {
		t.Fatalf("noise.json: %v", err)
	}
}

// A machine that is told it was removed and its sign-in ended deletes the sign-in it saved, and
// nothing else: it is still the same machine when it is enrolled again. Any other stop, a plain
// removal among them, leaves the sign-in where it is.
func TestARemovalThatEndedTheSignInDeletesTheSavedOne(t *testing.T) {
	setup := func() (string, *config.Device, config.Store) {
		dir := t.TempDir()
		dev := &config.Device{
			DeviceID: "box", Issuer: "https://id.example", ControlPlane: "https://cp.example",
			ClientID: "outpost-host", CredentialStore: "file",
		}
		if err := config.SaveDevice(dir, dev); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "noise.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := config.OpenStore(dir, "file", dev.DeviceID)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Set("refresh-token"); err != nil {
			t.Fatal(err)
		}
		return dir, dev, st
	}
	for _, stopped := range []error{conn.ErrRevoked, conn.ErrReplaced, enrol.ErrRevoked, context.Canceled, nil} {
		dir, dev, st := setup()
		forgetEndedSignIn(dir, dev, stopped)
		if token, err := st.Get(); err != nil || token != "refresh-token" {
			t.Fatalf("stopping with %v deleted the sign-in: %q %v", stopped, token, err)
		}
	}
	dir, dev, st := setup()
	forgetEndedSignIn(dir, dev, conn.ErrSignInEnded)
	if _, err := st.Get(); !errors.Is(err, config.ErrNoToken) {
		t.Fatalf("the saved sign-in is still there: %v", err)
	}
	if got, err := config.LoadDevice(dir); err != nil || got.DeviceID != "box" {
		t.Fatalf("the enrolment went with it: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "noise.json")); err != nil {
		t.Fatalf("the machine's own key went with it: %v", err)
	}
}

func TestPrintInstallNotesSendsWarningsToStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	printInstallNotes(&out, &errOut, []string{"wrote unit", "warning: no systemd", "  - option"})
	if out.String() != "wrote unit\n" || errOut.String() != "warning: no systemd\n  - option\n" {
		t.Fatalf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}
