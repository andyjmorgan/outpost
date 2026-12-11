package wire

import (
	"strings"
	"testing"
)

func TestValidatePushAgent(t *testing.T) {
	name := func(s string) *string { return &s }
	for _, ok := range []struct{ name, icon *string }{
		{nil, nil},
		{name("DevOps"), nil},
		{name("DevOps"), name("https://s3.andrewmorgan.ai/mcp-icons/devops-256.png")},
		{name(strings.Repeat("é", 64)), name("https://icons.example:8443/a.png?v=2")},
	} {
		if err := ValidatePushAgent(ok.name, ok.icon); err != nil {
			t.Errorf("%v %v: %v", ok.name, ok.icon, err)
		}
	}
	for _, bad := range []struct{ name, icon *string }{
		{name(""), nil},
		{name("  "), nil},
		{name(strings.Repeat("a", 65)), nil},
		{name("two\nlines"), nil},
		{name("two lines"), nil},
		{name("bad \xff utf8"), nil},
		{nil, name("https://icons.example/a.png")}, // an icon needs a name
		{name("A"), name("http://icons.example/a.png")},
		{name("A"), name("file:///etc/passwd")},
		{name("A"), name("data:image/png;base64,AAAA")},
		{name("A"), name("https:///a.png")},
		{name("A"), name("https://user:pass@icons.example/a.png")},
		{name("A"), name("https://icons.example/a b.png")},
		{name("A"), name("https://icons.example/" + strings.Repeat("a", 500))},
		{name("A"), name("")},
	} {
		if ValidatePushAgent(bad.name, bad.icon) == nil {
			t.Errorf("accepted %q %q", Val(bad.name, "<nil>"), Val(bad.icon, "<nil>"))
		}
	}
}

func TestPushAgentNameFitsTheLimit(t *testing.T) {
	for in, want := range map[string]string{
		"  DevOps ":             "DevOps",
		"Dev\nOps\tbot":         "Dev Ops bot",
		"":                      "",
		" ":                     "",
		strings.Repeat("x", 70): strings.Repeat("x", 63) + "…",
	} {
		got := PushAgentName(in)
		if got != want {
			t.Errorf("PushAgentName(%q) = %q, want %q", in, got, want)
		}
		if got != "" && ValidatePushAgent(&got, nil) != nil {
			t.Errorf("PushAgentName(%q) = %q, which the relay refuses", in, got)
		}
	}
}
