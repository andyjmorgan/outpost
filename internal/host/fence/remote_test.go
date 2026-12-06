package fence

import "testing"

// Only a path that starts at a drive letter is on a disk of a Windows machine. A UNC path is on
// whatever server it names, and a device path can name anything.
func TestOnlyADriveLetterIsThisMachine(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Users\me\notes.txt`:      true,
		`c:\`:                        true,
		`D:/work/repo`:               true,
		`\\evil.example\s\x`:         false,
		`//evil.example/s/x`:         false,
		`\\192.0.2.7\c$\Windows`:     false,
		`\\?\C:\Users\me`:            false,
		`\\?\UNC\evil.example\s\x`:   false,
		`\\.\pipe\outpost`:           false,
		`\\.\C:\Users\me`:            false,
		`\??\C:\Users\me`:            false,
		`\Users\me`:                  false,
		`C:`:                         false,
		`C:notes.txt`:                false,
		`1:\x`:                       false,
		`evil.example\s\x`:           false,
		``:                           false,
		`\`:                          false,
		`CC:\x`:                      false,
		`C:\\evil.example\s\x`:       true, // a folder on C:, whatever it is called
		`Z:\mapped\by\the\user\file`: true,
	} {
		if got := driveRooted(p); got != want {
			t.Errorf("driveRooted(%q) = %v, want %v", p, got, want)
		}
	}
}
