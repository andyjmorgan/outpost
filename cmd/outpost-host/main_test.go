package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/config"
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

func TestRestartCheck(t *testing.T) {
	var warn strings.Builder
	if err := restartCheck(update.Hold{}, false, &warn); err != nil || warn.Len() != 0 {
		t.Fatalf("nothing running: %v, %q", err, warn.String())
	}
	if err := restartCheck(update.Hold{Turns: 2}, false, &warn); err != nil || !strings.Contains(warn.String(), "2 turns running") {
		t.Fatalf("running turns only warn: %v, %q", err, warn.String())
	}
	warn.Reset()
	if err := restartCheck(update.Hold{Background: 1}, false, &warn); err != nil || !strings.Contains(warn.String(), "background tasks are stopped") {
		t.Fatalf("background tasks only warn: %v, %q", err, warn.String())
	}
	warn.Reset()
	err := restartCheck(update.Hold{NeedYou: 1}, false, &warn)
	if err == nil || !strings.Contains(err.Error(), "1 session needs you") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("a session waiting on you needs --force: %v", err)
	}
	if err := restartCheck(update.Hold{NeedYou: 1}, true, &warn); err != nil || !strings.Contains(warn.String(), "interrupted") {
		t.Fatalf("--force goes ahead with a warning: %v, %q", err, warn.String())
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

func TestPrintInstallNotesSendsWarningsToStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	printInstallNotes(&out, &errOut, []string{"wrote unit", "warning: no systemd", "  - option"})
	if out.String() != "wrote unit\n" || errOut.String() != "warning: no systemd\n  - option\n" {
		t.Fatalf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}
