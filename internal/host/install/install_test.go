package install

import (
	"encoding/xml"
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
