//go:build windows

package fence

import (
	"path/filepath"
	"strings"
)

// remote reports whether p (absolute and cleaned) is anywhere but on a drive letter. Resolve
// refuses such a path before it touches the disk: resolving the symlinks of \\server\share\x, or
// merely asking whether it exists, makes Windows connect to that server and offer it the user's
// credentials (an NTLM hash anyone can then work on), and the server is whatever the caller
// wrote. Device paths (\\?\, \\.\, \??\) are refused with it: they name the same places, UNC
// included, under a prefix the checks that follow would not see through. A home directory that
// is itself on a share (a redirected profile) keeps its own volume: the agent already lives there.
func (f Fence) remote(p string) bool {
	if driveRooted(p) {
		return false
	}
	vol := filepath.VolumeName(p)
	for _, home := range []string{f.Home, f.realHome} {
		if hv := filepath.VolumeName(home); !driveRooted(home) && strings.HasPrefix(hv, `\\`) && !strings.HasPrefix(hv, `\\?`) && !strings.HasPrefix(hv, `\\.`) && strings.EqualFold(vol, hv) {
			return false
		}
	}
	return true
}
