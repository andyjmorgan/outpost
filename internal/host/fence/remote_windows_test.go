//go:build windows

package fence

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A path on another machine, or under a device prefix, is refused as it is written: nothing is
// resolved or looked up first, which is what would make Windows sign in to the server it names.
// The servers named here do not exist, so a lookup would also take seconds to fail.
func TestResolveRefusesPathsOffTheMachinesDrives(t *testing.T) {
	home := t.TempDir()
	f := New(home).Protect(filepath.Join(home, "state"))
	for _, p := range []string{
		`\\outpost-test.invalid\share\file.txt`,
		`//outpost-test.invalid/share/file.txt`,
		`\\outpost-test.invalid\share`,
		`\\?\UNC\outpost-test.invalid\share\file.txt`,
		`\\?\` + filepath.Join(home, "notes.txt"),
		`\\.\pipe\outpost-test`,
		`\\.\` + filepath.Join(home, "notes.txt"),
	} {
		for _, allow := range []bool{false, true} {
			_, err := f.Resolve(p, allow)
			var we *wire.Error
			if !errors.As(err, &we) || we.Code != wire.CodeBadParams {
				t.Errorf("Resolve(%q, %v) = %v; want refused as not on this machine", p, allow, err)
				continue
			}
			if data, _ := we.Data.(map[string]string); data["reason"] != "notLocal" {
				t.Errorf("Resolve(%q, %v) was refused for %v", p, allow, we.Data)
			}
		}
	}
	for _, p := range []string{"~", "notes.txt", filepath.Join(home, "work", "repo"), `~/work`} {
		if _, err := f.Resolve(p, false); err != nil {
			t.Errorf("Resolve(%q) = %v; want allowed", p, err)
		}
	}
	if _, err := f.Resolve(filepath.VolumeName(home)+`\`, true); err != nil {
		t.Errorf("the drive's root with allowOutside: %v", err)
	}
	// A home on a share keeps its own share and no other.
	shared := Fence{Home: `\\files.corp\home\me`, realHome: `\\files.corp\home\me`}
	if shared.remote(`\\files.corp\home\me\notes.txt`) || !shared.remote(`\\outpost-test.invalid\home\me`) || !shared.remote(`\\?\UNC\files.corp\home\me`) {
		t.Error("a home on a share: its own share must stay reachable, and only that")
	}
}
