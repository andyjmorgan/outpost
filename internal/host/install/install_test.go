package install

import (
	"encoding/xml"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestSystemdUnit(t *testing.T) {
	unit := SystemdUnitText(Spec{Binary: "/home/u/bin/dws host", Env: map[string]string{"OUTPOST_CONTROL_PLANE": "https://x/%y"}})
	for _, want := range []string{
		`ExecStart="/home/u/bin/dws host" run`,
		`Environment="OUTPOST_CONTROL_PLANE=https://x/%%y"`,
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
}

func TestLaunchdPlistIsXML(t *testing.T) {
	plist := LaunchdPlistText(Spec{Binary: "/Users/u/bin/outpost-host", Env: map[string]string{"OUTPOST_ISSUER": "https://a?b&c"}}, "/Users/u/Library/Logs/outpost-host.log")
	if err := xml.Unmarshal([]byte(plist), new(any)); err != nil {
		t.Fatalf("plist is not XML: %v\n%s", err, plist)
	}
	for _, want := range []string{"<string>" + LaunchdLabel + "</string>", "<string>run</string>", "https://a?b&amp;c", "<key>SuccessfulExit</key>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q", want)
		}
	}
}

func TestInstallWithoutUserSystemd(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd only")
	}
	for _, tc := range []struct {
		out string
		err error
	}{
		{"Failed to connect to bus: Connection refused", errors.New("exit status 1")},
		{"System has not been booted with systemd as init system (PID 1). Can't operate.", errors.New("exit status 1")},
		{"", &exec.Error{Name: "systemctl", Err: exec.ErrNotFound}},
	} {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		run := func(string, ...string) (string, error) { return tc.out, tc.err }
		notes, err := Install(Spec{Binary: "/bin/true", Home: t.TempDir()}, true, run)
		if err != nil {
			t.Fatalf("%q: want a warning, not an error: %v", tc.out, err)
		}
		all := strings.Join(notes, "\n")
		if !strings.Contains(all, "warning: systemd user services are unavailable") || !strings.Contains(all, "enable-linger") || !strings.Contains(all, "outpost-host run") {
			t.Fatalf("%q: notes %q", tc.out, all)
		}
	}
}
