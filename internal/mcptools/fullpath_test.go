package mcptools

import "testing"

// A folder is a full path on a Unix machine or on a Windows one.
func TestFullPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/home/me/work": true, `C:\Users\me\work`: true, "c:/work": true, `\\server\share\work`: true,
		"": false, "work": false, "./work": false, `..\work`: false, "C:work": false, "C:": false, `1:\work`: false,
	} {
		if got := fullPath(p); got != want {
			t.Errorf("fullPath(%q) = %v, want %v", p, got, want)
		}
	}
}
